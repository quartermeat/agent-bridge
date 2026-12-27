package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
)

func (q *chatTimerQueue) outstanding() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.active) != 0 || len(q.pending) != 0
}

// Replace the process only at the prompt, while the input reader is idle.
// Resolve the installed path instead of executing /proc/self/exe, which would
// run the old image after an atomic update. Both entrypoints authenticate anew.
func (s *harnessSession) restartCarl(name string, replace func(string, []string, []string) error) error {
	if s.Timers.outstanding() {
		return errors.New("wait for your chat timers to finish, then use /restart")
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(path) {
		return errors.New("cannot locate the installed Carl executable")
	}
	args := []string{"carl"}
	if name == "agent-bridge local" {
		args = []string{"agent-bridge", "local"}
	}
	args = append(args, "--model", s.Model, "--cwd", s.Cwd)
	if s.ContextOverride != 0 {
		args = append(args, "--context-limit", strconv.Itoa(s.ContextOverride))
	}

	s.status("Carl: restarting with a fresh chat. Please authenticate again.")
	// Successful exec replaces all goroutines and never runs deferred cleanup.
	// The heartbeat refreshes only the timestamp, leaving this exit intact.
	s.publishActivity("exit", "", false, false)
	if err := replace(path, args, os.Environ()); err != nil {
		s.publishActivity("ready", "", false, false)
		return err
	}
	return nil
}
