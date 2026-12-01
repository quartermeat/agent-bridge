package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func inspectionFixture(t *testing.T) (string, string, string) {
	t.Helper()
	home := t.TempDir()
	id := "20261201T215743-156712"
	job := filepath.Join(home, ".local", "state", "agent-bridge", "jobs", id)
	if err := os.MkdirAll(job, 0700); err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(job, "events.jsonl")
	if err := os.WriteFile(events, []byte("first\nsecond\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return home, job, events
}

func TestInspectionRecognizedShapes(t *testing.T) {
	home, job, events := inspectionFixture(t)
	cases := []struct {
		command, executable, grep string
	}{
		{"systemctl --user status agent-bridge-monitor.service", "/usr/bin/systemctl", ""},
		{"systemctl --user status agent-bridge-monitor", "/usr/bin/systemctl", ""},
		{"systemctl status 'agent-bridge*'", "/usr/bin/systemctl", ""},
		{"journalctl --user -u agent-bridge-monitor -n 20", "/usr/bin/journalctl", ""},
		{"systemctl --user list-units --all | grep agent-bridge", "/usr/bin/systemctl", "agent-bridge"},
		{"systemctl list-units --type=service | grep 20261201T215743-156712", "/usr/bin/systemctl", "20261201T215743-156712"},
		{"tail -n 20 '$HOME/.local/state/agent-bridge/jobs/20261201T215743-156712/events.jsonl'", "/usr/bin/tail", ""},
		{"ls -ld " + job + "/", "/usr/bin/ls", ""},
		{"tail -n 200 " + events, "/usr/bin/tail", ""},
	}
	for _, tc := range cases {
		t.Run(tc.command, func(t *testing.T) {
			got, ok := parseInspectionWithHome(tc.command, home)
			if !ok || got.path != tc.executable || got.grep != tc.grep {
				t.Fatalf("parsed: %+v, ok=%v", got, ok)
			}
		})
	}
}

func TestInspectionRejectsShellAndUnrecognizedActions(t *testing.T) {
	home, job, events := inspectionFixture(t)
	bad := []string{
		"systemctl --user restart agent-bridge-monitor.service",
		"systemctl --user status ssh.service",
		"systemctl --user status agent-bridge-monitor.service --lines=100",
		"journalctl --user -u agent-bridge-monitor -n 201",
		"systemctl list-units --all | grep -E agent-bridge",
		"systemctl list-units --all | grep agent-bridge; touch /tmp/x",
		"systemctl list-units --all | grep agent-bridge | cat",
		"systemctl status agent-bridge-monitor.service && touch /tmp/x",
		"systemctl status agent-bridgex.service",
		"journalctl -u agent-bridge -n 0",
		"tail -n 201 " + events,
		"systemctl status $(touch /tmp/x)",
		"systemctl status `touch /tmp/x`",
		"tail -n 20 " + events + " > /tmp/x",
		"ls -ld " + job + "/../other",
		"ls -ld " + filepath.Join(home, ".local", "state", "agent-bridge", "jobs"),
	}
	for _, command := range bad {
		if got, ok := parseInspectionWithHome(command, home); ok {
			t.Errorf("accepted %q as %+v", command, got)
		}
	}
	outside := t.TempDir()
	if err := os.Remove(events); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "events.jsonl"), events); err != nil {
		t.Fatal(err)
	}
	if _, ok := parseInspectionWithHome("tail -n 20 "+events, home); ok {
		t.Fatal("accepted symlinked events file")
	}
	if err := os.RemoveAll(job); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, job); err != nil {
		t.Fatal(err)
	}
	if _, ok := parseInspectionWithHome("ls -ld "+job, home); ok {
		t.Fatal("accepted symlinked job directory")
	}
}

func TestInspectionDefaultExecutionAndConfirmation(t *testing.T) {
	home, job, events := inspectionFixture(t)
	t.Setenv("HOME", home)
	s := harnessSession{Cwd: t.TempDir(), Role: "epm", Write: true, Interactive: true}
	confirmed := 0
	s.Confirm = func(string) bool { confirmed++; return false }
	for _, tc := range []struct{ command, want string }{
		{"tail -n 20 " + events, "second"},
		{"ls -ld " + job, "20261201T215743-156712"},
	} {
		got := harnessTestCall(&s, context.Background(), "run_command", map[string]string{"command": tc.command})
		if !strings.Contains(got, tc.want) || confirmed != 0 {
			t.Fatalf("%q: result=%q confirmations=%d", tc.command, got, confirmed)
		}
	}
	for _, command := range []string{
		"systemctl --user status agent-bridge-monitor.service",
		"journalctl --user -u agent-bridge-monitor -n 20",
		"systemctl --user list-units --all | grep agent-bridge",
		"systemctl --user list-units --type=service | grep 20261201T215743-156712",
	} {
		if got := harnessTestCall(&s, context.Background(), "run_command", map[string]string{"command": command}); strings.Contains(got, "user denied") || confirmed != 0 {
			t.Fatalf("%q required confirmation: %q, %d", command, got, confirmed)
		}
	}
	for _, command := range []string{"touch " + filepath.Join(home, "marker"), "systemctl --user status ssh.service", "tail -n 20 " + events + "; true"} {
		if got := harnessTestCall(&s, context.Background(), "run_command", map[string]string{"command": command}); got != "error: user denied" {
			t.Fatalf("%q: %q", command, got)
		}
	}
	if confirmed != 3 {
		t.Fatalf("confirmations=%d", confirmed)
	}
	s.PromptFile = true
	if got := harnessTestCall(&s, context.Background(), "run_command", map[string]string{"command": "tail -n 20 " + events}); got != "error: user denied" {
		t.Fatalf("prompt-file: %q", got)
	}
	s.PromptFile = false
	s.JobID = "job"
	if got := harnessTestCall(&s, context.Background(), "run_command", map[string]string{"command": "tail -n 20 " + events}); got != "error: user denied" {
		t.Fatalf("bridge job: %q", got)
	}
	s.JobID = ""
	s.Yes = true
	if got := harnessTestCall(&s, context.Background(), "run_command", map[string]string{"command": "touch " + filepath.Join(home, "marker")}); got != "" {
		t.Fatalf("--yes: %q", got)
	}
	if _, err := os.Stat(filepath.Join(home, "marker")); err != nil {
		t.Fatalf("--yes did not execute: %v", err)
	}
}
