package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type explorerControl struct {
	mu         sync.Mutex
	workMu     sync.Mutex
	commandMu  sync.Mutex
	mode       string
	paused     bool
	running    string
	generation uint64
	resumed    bool
}

func (c *explorerControl) currentGeneration() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// pauseSelf is a pause the explorer decides on; only the operator resumes it.
func (c *explorerControl) pauseSelf() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.paused = true
	c.generation++
}

// takeResumed reports, once, that the operator resumed the explorer.
func (c *explorerControl) takeResumed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.resumed
	c.resumed = false
	return v
}

func (c *explorerControl) autonomous() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.latchInputLock()
	return c.mode != "manual" && !c.paused
}

// latchInputLock pauses on a user lock, so that unlocking does not resume the
// explorer. The caller holds c.mu.
func (c *explorerControl) latchInputLock() {
	if !c.paused && inputLocked() {
		c.paused = true
		c.generation++
	}
}
func (c *explorerControl) state() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.latchInputLock()
	return map[string]any{"mode": c.mode, "paused": c.paused, "running": c.running}
}
func explorerSocketPath(state string) string { return filepath.Join(state, "explorer", "control.sock") }

var explorerUIDCheck = func(c net.Conn) bool { uid, err := voicePeerUID(c); return err == nil && uid == uint32(os.Getuid()) }

func (e *explorer) startControl(ctx context.Context) (func(), error) {
	path := explorerSocketPath(e.config.StateDir)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("control path already exists")
		}
		if c, dialErr := net.DialTimeout("unix", path, 100*time.Millisecond); dialErr == nil {
			c.Close()
			return nil, errors.New("explorer already running")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		listener.Close()
		return nil, err
	}
	controlCtx, cancel := context.WithCancel(ctx)
	var clients sync.WaitGroup
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			clients.Add(1)
			go func() { defer clients.Done(); e.handleControlConn(controlCtx, conn) }()
		}
	}()
	return func() { cancel(); listener.Close(); <-done; clients.Wait(); os.Remove(path) }, nil
}
func (e *explorer) handleControlConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-closed:
		}
	}()
	if !explorerUIDCheck(conn) {
		return
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 4096), 64<<10)
	enc := json.NewEncoder(conn)
	for scanner.Scan() {
		var req struct {
			Op      string         `json:"op"`
			Name    string         `json:"name"`
			Args    map[string]any `json:"args"`
			Mode    string         `json:"mode"`
			By      string         `json:"by"`
			Kind    string         `json:"kind"`
			Near    *explorerPoint `json:"near"`
			RadiusM float64        `json:"radius_m"`
			Limit   int            `json:"limit"`
		}
		if json.Unmarshal(scanner.Bytes(), &req) != nil {
			_ = enc.Encode(map[string]any{"ok": false, "reason": "invalid request"})
			continue
		}
		reply := e.controlRequest(ctx, req.Op, req.Name, req.Args, req.Mode, req.By, req.Kind, req.Near, req.RadiusM, req.Limit)
		if enc.Encode(reply) != nil {
			return
		}
	}
}
func (e *explorer) controlRequest(ctx context.Context, op, name string, args map[string]any, mode, by, kind string, near *explorerPoint, radius float64, limit int) map[string]any {
	switch op {
	case "status":
		e.control.workMu.Lock()
		defer e.control.workMu.Unlock()
		return map[string]any{"ok": true, "control": e.control.state(), "visited": e.visited(), "cells": len(e.grid.Cells), "last_routines": append([]explorerRoutineLog(nil), e.lastRoutines...)}
	case "list_routines":
		rows := make([]map[string]string, 0, len(explorerRoutines))
		for _, r := range explorerRoutines {
			rows = append(rows, map[string]string{"name": r.Name, "help": r.Help})
		}
		return map[string]any{"ok": true, "routines": rows}
	case "pause", "resume", "set_mode":
		if (op == "resume" || op == "set_mode" && mode == "autonomous") && inputLocked() {
			return map[string]any{"ok": false, "reason": inputLockMessage}
		}
		e.control.mu.Lock()
		if op == "set_mode" {
			if mode != "manual" && mode != "autonomous" {
				e.control.mu.Unlock()
				return map[string]any{"ok": false, "reason": "invalid mode"}
			}
			e.control.mode = mode
			e.control.generation++
		}
		if op == "pause" {
			e.control.paused = true
			e.control.generation++
		}
		if op == "resume" {
			e.control.paused = false
			e.control.resumed = true
			e.control.generation++
		}
		response := map[string]any{"ok": true, "mode": e.control.mode, "paused": e.control.paused}
		e.control.mu.Unlock()
		if op == "pause" || op == "set_mode" && mode == "manual" {
			e.control.workMu.Lock()
			e.control.workMu.Unlock()
		}
		return response
	case "run_routine":
		e.control.commandMu.Lock()
		defer e.control.commandMu.Unlock()
		if _, ok := explorerRoutine(name); !ok {
			return map[string]any{"ok": false, "reason": "unknown routine"}
		}
		e.control.mu.Lock()
		e.control.latchInputLock()
		wasPaused := e.control.paused
		e.control.paused = true
		generation := e.control.generation
		e.control.mu.Unlock()
		e.control.workMu.Lock()
		e.control.mu.Lock()
		e.control.running = name
		e.control.mu.Unlock()
		if by == "" {
			by = "operator"
		}
		result := e.runRoutine(ctx, name, args, by)
		e.control.mu.Lock()
		e.control.running = ""
		if e.control.generation == generation {
			e.control.paused = wasPaused
		}
		e.control.latchInputLock()
		e.control.mu.Unlock()
		e.control.workMu.Unlock()
		return map[string]any{"ok": result.OK, "reason": result.Reason, "evidence": result.Evidence}
	case "map_query":
		rows, err := e.mapQuery(kind, near, radius, limit)
		if err != nil {
			return map[string]any{"ok": false, "reason": err.Error()}
		}
		return map[string]any{"ok": true, "actors": rows}
	}
	return map[string]any{"ok": false, "reason": "unknown operation"}
}
func (e *explorer) mapQuery(kind string, near *explorerPoint, radius float64, limit int) ([]map[string]any, error) {
	if radius < 0 || limit < 0 || limit > 1000 {
		return nil, errors.New("invalid map query")
	}
	if limit == 0 {
		limit = 100
	}
	f, err := os.Open(e.mapPath())
	if errors.Is(err, os.ErrNotExist) {
		return []map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rows := []map[string]any{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		var row struct {
			Kind  string        `json:"kind"`
			Loc   explorerPoint `json:"loc"`
			Name  string        `json:"name"`
			Class string        `json:"class"`
		}
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			continue
		}
		if kind != "" && row.Kind != kind {
			continue
		}
		if near != nil && radius > 0 && explorerDistance(*near, row.Loc) > radius {
			continue
		}
		rows = append(rows, map[string]any{"kind": row.Kind, "loc": row.Loc, "name": row.Name, "class": row.Class})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if near != nil {
		slices.SortFunc(rows, func(a, b map[string]any) int {
			pa := a["loc"].(explorerPoint)
			pb := b["loc"].(explorerPoint)
			da := explorerDistance(*near, pa)
			db := explorerDistance(*near, pb)
			if da < db {
				return -1
			}
			if da > db {
				return 1
			}
			return strings.Compare(a["name"].(string), b["name"].(string))
		})
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}
func explorerControlCall(ctx context.Context, stateDir, op string, args map[string]any) map[string]any {
	c, err := net.DialTimeout("unix", explorerSocketPath(stateDir), 500*time.Millisecond)
	if err != nil {
		return map[string]any{"ok": false, "reason": "explorer not running"}
	}
	defer c.Close()
	deadline := time.Now().Add(8 * time.Minute)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.SetDeadline(deadline)
	req := map[string]any{}
	for k, v := range args {
		req[k] = v
	}
	req["op"] = op
	if json.NewEncoder(c).Encode(req) != nil {
		return map[string]any{"ok": false, "reason": "explorer control unavailable"}
	}
	var response map[string]any
	if json.NewDecoder(c).Decode(&response) != nil {
		return map[string]any{"ok": false, "reason": "explorer control unavailable"}
	}
	return response
}
