package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const inputLockMessage = "input locked by user (double Super); run 'agent-bridge input resume'"

var errInputLocked = errors.New(inputLockMessage)

type inputGuardEvent struct {
	at      time.Time
	super   bool
	pressed bool
}

type inputTapDetector struct {
	firstPress time.Time
	press      time.Time
	taps       int
	down       bool
}

// event reports whether e completes a Super double tap: two taps, each shorter
// than 300 ms, within 400 ms in total and with no other key in between.
func (d *inputTapDetector) event(e inputGuardEvent) bool {
	if !e.super {
		if e.pressed {
			*d = inputTapDetector{}
		}
		return false
	}
	if e.pressed {
		if d.down {
			return false
		}
		if d.taps == 0 || e.at.Sub(d.firstPress) > 400*time.Millisecond {
			d.firstPress = e.at
			d.taps = 0
		}
		d.press, d.down = e.at, true
		return false
	}
	if !d.down {
		return false
	}
	d.down = false
	if e.at.Sub(d.press) >= 300*time.Millisecond {
		*d = inputTapDetector{}
		return false
	}
	if e.at.Sub(d.firstPress) > 400*time.Millisecond {
		// Too slow as a pair, but this short tap can start the next one.
		d.firstPress, d.taps = d.press, 1
		return false
	}
	d.taps++
	if d.taps == 2 {
		*d = inputTapDetector{}
		return true
	}
	return false
}

// inputLocked reports whether the user has locked automated input. It also checks
// the default state directory, so that an AGENT_BRIDGE_STATE_DIR override cannot
// hide the guard's lock. A failed stat denies input, since a permission error
// must not defeat the lock.
func inputLocked() bool {
	state, err := root()
	if err != nil {
		return true
	}
	dirs := []string{state}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "state", "agent-bridge"))
	}
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, "input.lock")); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// inputAction reports whether a game mailbox tool moves the player.
func inputAction(name string) bool {
	switch name {
	case "move", "move_to", "turn", "look_at", "jump":
		return true
	}
	return false
}

// inputGuardedAction runs a mailbox action unless input is locked. If the lock
// appears while the action is in flight, it abandons the wait and sends another
// stop, which covers a request written just after the guard's own stop.
func inputGuardedAction(ctx context.Context, mailbox string, call func(context.Context) map[string]any) map[string]any {
	if inputLocked() {
		return crewmateToolText(inputLockMessage, true)
	}
	callCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-callCtx.Done():
				return
			case <-ticker.C:
				if inputLocked() {
					cancel()
					return
				}
			}
		}
	}()
	result := call(callCtx)
	cancel()
	<-done
	if inputLocked() {
		if err := inputGuardStopRequest(mailbox); err != nil {
			log.Print("input guard mailbox stop failed")
		}
		return crewmateToolText(inputLockMessage, true)
	}
	return result
}

func inputGuardStopRequest(mailbox string) error {
	id := fmt.Sprintf("r-lock-%d-%d", os.Getpid(), time.Now().UnixNano())
	crewmateReqMu.Lock()
	defer crewmateReqMu.Unlock()
	return crewmateAppend(filepath.Join(mailbox, "req.jsonl"), map[string]any{"v": 1, "id": id, "tool": "stop", "args": map[string]any{}})
}

type inputGuardExec func(context.Context, string, ...string) error

func realInputGuardExec(ctx context.Context, name string, args ...string) error {
	return exec.CommandContext(ctx, name, args...).Run()
}

var inputGuardMu sync.Mutex

var inputGuardKill = inputGuardKillXdotool

// inputGuardWriteLock publishes the lock file atomically. An existing lock is
// kept, so it records the first trigger.
func inputGuardWriteLock(state string) error {
	if err := os.MkdirAll(state, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(state, ".input.lock-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = tmp.Chmod(0600)
	if err == nil {
		err = json.NewEncoder(tmp).Encode(map[string]any{"t": time.Now().UTC().Format(time.RFC3339Nano), "by": "double-super"})
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	// Linking a complete temporary file provides exclusive, atomic publication.
	if err := os.Link(tmp.Name(), filepath.Join(state, "input.lock")); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

// inputGuardLockMailbox stops the game pawn and any Captain using the mailbox.
// The lock must precede captain.stop: a locked explorer pauses instead of exiting.
func inputGuardLockMailbox(mailbox string) error {
	info, err := os.Stat(mailbox)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	lockErr := os.WriteFile(filepath.Join(mailbox, "input.lock"), nil, 0600)
	return errors.Join(lockErr, inputGuardStopRequest(mailbox), os.WriteFile(filepath.Join(mailbox, "captain.stop"), nil, 0600))
}

// inputGuardLock stops all automated input. Every step runs even if an earlier
// one fails, and repeating it is safe.
func inputGuardLock(state, mailbox string, run inputGuardExec) error {
	inputGuardMu.Lock()
	defer inputGuardMu.Unlock()
	lockErr := inputGuardWriteLock(state)
	if lockErr != nil {
		log.Print("input guard lock write failed")
	}
	inputGuardKill()
	mailboxErr := inputGuardLockMailbox(mailbox)
	if mailboxErr != nil {
		log.Print("input guard mailbox stop failed")
	}
	// Each step has its own deadline so that a slow one cannot starve the next.
	step := func(timeout time.Duration, f func(context.Context)) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		f(ctx)
	}
	for _, args := range [][]string{
		{"keyup", "Shift_L", "Shift_R", "Control_L", "Control_R", "Alt_L", "Alt_R", "Super_L", "Super_R", "w", "a", "s", "d", "e"},
		{"mouseup", "1"},
		{"mouseup", "2"},
		{"mouseup", "3"},
	} {
		step(time.Second, func(ctx context.Context) { _ = run(ctx, "xdotool", args...) })
	}
	// The explorer pauses on receipt but replies only after its routine ends.
	step(time.Second, func(ctx context.Context) {
		_ = explorerControlCall(ctx, state, "pause", map[string]any{"by": "double-super"})
	})
	step(3*time.Second, func(ctx context.Context) {
		_ = run(ctx, "notify-send", "-u", "critical", "Agent input stopped", "Run: agent-bridge input resume")
	})
	log.Print("input guard locked")
	return errors.Join(lockErr, mailboxErr)
}

// inputGuardKillXdotool kills this user's xdotool processes.
func inputGuardKillXdotool() {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		proc := filepath.Join("/proc", entry.Name())
		info, err := os.Stat(proc)
		if err != nil {
			continue
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Uid != uint32(os.Getuid()) {
			continue
		}
		comm, err := os.ReadFile(filepath.Join(proc, "comm"))
		if err == nil && strings.TrimSpace(string(comm)) == "xdotool" {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

// inputGuardResume removes captain.stop before the locks, so a waiting explorer
// never sees a stop file without its lock. The state lock goes last: input stays
// locked if an earlier removal fails.
func inputGuardResume(state, mailbox string) error {
	for _, path := range []string{filepath.Join(mailbox, "captain.stop"), filepath.Join(mailbox, "input.lock"), filepath.Join(state, "input.lock")} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func inputCommand(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: agent-bridge input status|lock|resume")
	}
	state, err := root()
	if err != nil {
		return err
	}
	mailbox, err := defaultCrewmateMailbox()
	if err != nil {
		return err
	}
	switch args[0] {
	case "status":
		if inputLocked() {
			fmt.Println("input locked")
		} else {
			fmt.Println("input enabled")
		}
	case "lock":
		if err := inputGuardLock(state, mailbox, realInputGuardExec); err != nil {
			return err
		}
		fmt.Println("input locked")
	case "resume":
		if err := inputGuardResume(state, mailbox); err != nil {
			return err
		}
		if inputLocked() {
			return errors.New("input still locked in the default state directory; unset AGENT_BRIDGE_STATE_DIR and resume again")
		}
		fmt.Println("input enabled; the explorer stays paused: call the explorer-mcp 'resume' tool to continue it")
	default:
		return errors.New("usage: agent-bridge input status|lock|resume")
	}
	return nil
}

func inputGuardCommand(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: agent-bridge input-guard")
	}
	state, err := root()
	if err != nil {
		return err
	}
	mailbox, err := defaultCrewmateMailbox()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return watchDoubleSuper(ctx, func() {
		// The failed steps are already logged; the daemon must keep watching.
		_ = inputGuardLock(state, mailbox, realInputGuardExec)
	})
}
