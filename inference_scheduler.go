package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// A worker reaches interactive priority after two aging intervals. Once
// promoted, older requests win even against fresh interactive traffic.
const inferenceAging = 5 * time.Second

type inferenceWaiter struct {
	ID       string `json:"-"`
	Role     string `json:"role"`
	PID      int    `json:"pid"`
	Priority int    `json:"priority"`
	AgeMS    int64  `json:"age_ms"`
}

func inferenceRole(role string) string {
	switch role {
	case "dispatcher", "interactive", "epm":
		return role
	default:
		return "worker"
	}
}
func inferencePriority(role string, age time.Duration) int {
	base := 0
	switch role {
	case "dispatcher", "interactive":
		base = 2
	case "epm":
		base = 1
	}
	return min(2, base+int(age/inferenceAging))
}

// Each ticket holds a kernel lock until granted or canceled. A process exit
// releases it automatically, including when the PID still exists as a zombie.
// Call under the directory guard to serialize publication and dead-ticket GC.
func inferenceWaiters(dir string, now time.Time) ([]inferenceWaiter, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	queue := []inferenceWaiter{}
	for _, e := range entries {
		parts := strings.Split(e.Name(), ".")
		if len(parts) != 4 {
			continue
		}
		stamp, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		path := filepath.Join(dir, e.Name())
		f, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			err = os.Remove(path)
			f.Close()
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			continue
		}
		f.Close()
		if err != syscall.EWOULDBLOCK {
			return nil, err
		}
		age := max(time.Duration(0), now.Sub(time.Unix(0, stamp)))
		queue = append(queue, inferenceWaiter{e.Name(), parts[2], pid, inferencePriority(parts[2], age), age.Milliseconds()})
	}
	sort.Slice(queue, func(i, j int) bool {
		if queue[i].Priority != queue[j].Priority {
			return queue[i].Priority > queue[j].Priority
		}
		return queue[i].ID < queue[j].ID
	})
	return queue, nil
}

func inferenceQueueDir(state string) (string, error) {
	dir := filepath.Join(state, "waiters")
	return dir, os.MkdirAll(dir, 0700)
}

func acquireInference(ctx context.Context, role string) (func(), error) {
	state, err := modelStateDir()
	if err != nil {
		return nil, err
	}
	dir, err := inferenceQueueDir(state)
	if err != nil {
		return nil, err
	}
	var ticket *os.File
	err = withModelLock(dir, func() error {
		var e error
		ticket, e = os.CreateTemp(dir, fmt.Sprintf("%019d.%d.%s.", time.Now().UnixNano(), os.Getpid(), inferenceRole(role)))
		if e != nil {
			return e
		}
		return syscall.Flock(int(ticket.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	})
	activePath := ""
	if ticket != nil {
		defer func() {
			if activePath == "" {
				os.Remove(ticket.Name())
				ticket.Close()
			}
		}()
	}
	if err != nil {
		return nil, err
	}
	gate, err := os.OpenFile(filepath.Join(state, "harness.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	granted := false
	defer func() {
		if !granted {
			gate.Close()
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		err = withModelLock(dir, func() error {
			queue, e := inferenceWaiters(dir, time.Now())
			if e != nil {
				return e
			}
			if len(queue) == 0 || queue[0].ID != filepath.Base(ticket.Name()) {
				return nil
			}
			e = syscall.Flock(int(gate.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
			if e == syscall.EWOULDBLOCK {
				return nil
			}
			if e != nil {
				return e
			}
			// Check published yield reservations while holding the inference gate.
			var leases []modelLease
			e = withModelLock(state, func() error { var err error; leases, err = liveModelLeases(state); return err })
			if e != nil {
				return e
			}
			if len(leases) > 0 {
				return syscall.Flock(int(gate.Fd()), syscall.LOCK_UN)
			}
			path := filepath.Join(dir, "active."+filepath.Base(ticket.Name()))
			if err := os.Rename(ticket.Name(), path); err != nil {
				return err
			}
			activePath = path
			granted = true
			return nil
		})
		if err != nil {
			return nil, err
		}
		if granted {
			return func() {
				// A nonempty gate records the last completed inference for the keeper.
				os.Remove(activePath)
				ticket.Close()
				gate.WriteAt([]byte{1}, 0)
				gate.Close()
			}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Background residency changes may start only in an idle gap. Leave time for
// a foreground turn to run tools and submit its next model request.
func idleInferenceGate(state string) (func(), error) {
	dir, err := inferenceQueueDir(state)
	if err != nil {
		return nil, err
	}
	var unlock func()
	err = withModelLock(dir, func() error {
		queue, err := inferenceWaiters(dir, time.Now())
		if err != nil || len(queue) > 0 {
			return err
		}
		gate, err := os.OpenFile(filepath.Join(state, "harness.lock"), os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		defer func() {
			if unlock == nil {
				gate.Close()
			}
		}()
		err = syscall.Flock(int(gate.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == syscall.EWOULDBLOCK {
			return nil
		}
		if err != nil {
			return err
		}
		info, err := gate.Stat()
		if err != nil {
			return err
		}
		if info.Size() > 0 && time.Since(info.ModTime()) < 2*inferenceAging {
			return nil
		}
		unlock = func() { gate.Close() }
		return nil
	})
	return unlock, err
}

// Caller holds the queue guard. A live active ticket identifies a scheduled
// owner. The gate probe also detects older binaries and residency operations.
func inferenceOwner(state, dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		fields := strings.Split(entry.Name(), ".")
		if len(fields) != 5 || fields[0] != "active" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		f, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			os.Remove(path)
		}
		f.Close()
		if err == syscall.EWOULDBLOCK {
			return fields[3], nil
		}
		if err != nil {
			return "", err
		}
	}
	gate, err := os.Open(filepath.Join(state, "harness.lock"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer gate.Close()
	err = syscall.Flock(int(gate.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == syscall.EWOULDBLOCK {
		return "unclassified", nil
	}
	return "", err
}
