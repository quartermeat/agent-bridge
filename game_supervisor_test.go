package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSupervisorProcessAndHeartbeat(t *testing.T) {
	proc := t.TempDir()
	pidDir := filepath.Join(proc, "123")
	if err := os.Mkdir(pidDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pidDir, "cmdline"), []byte("/game/StarRuptureGameSteam-Win64-Shipping.exe\x00"), 0600); err != nil {
		t.Fatal(err)
	}
	pid, err := supervisorGamePID(proc)
	if err != nil || pid != 123 {
		t.Fatalf("pid=%d err=%v", pid, err)
	}
	mailbox := t.TempDir()
	now := time.Now()
	state := filepath.Join(mailbox, "state.json")
	if err := os.WriteFile(state, []byte(`{"seq":1,"main_menu":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	age, sig, menu, err := supervisorHeartbeat(mailbox, now)
	if err != nil || sig == "" || !menu || age > time.Second {
		t.Fatalf("age=%v sig=%q menu=%v err=%v", age, sig, menu, err)
	}
}

func TestSupervisorPauseLaunchStatusAndBackoff(t *testing.T) {
	mailbox, state := t.TempDir(), t.TempDir()
	now := time.Now().Truncate(time.Second)
	launches := 0
	s := &supervisor{mailbox: mailbox, stateDir: state, notes: filepath.Join(state, "notes.md"), procDir: t.TempDir(), now: func() time.Time { return now }, launch: func() error { launches++; return nil }, logf: func(string, ...any) {}}
	pause := filepath.Join(state, "game-supervisor", "paused")
	if err := os.MkdirAll(filepath.Dir(pause), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pause, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.tick(); err != nil {
		t.Fatal(err)
	}
	if launches != 0 {
		t.Fatal("launched while paused")
	}
	if err := os.Remove(pause); err != nil {
		t.Fatal(err)
	}
	stop := filepath.Join(mailbox, "captain.stop")
	if err := os.WriteFile(stop, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.tick(); err != nil {
		t.Fatal(err)
	}
	if launches != 0 {
		t.Fatal("launched with captain.stop")
	}
	if err := os.Remove(stop); err != nil {
		t.Fatal(err)
	}
	if err := s.tick(); err != nil {
		t.Fatal(err)
	}
	if launches != 1 || !supervisorExists(filepath.Join(mailbox, "autostart.flag")) {
		t.Fatalf("launches=%d flag missing", launches)
	}
	b, err := os.ReadFile(filepath.Join(state, "game-supervisor", "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var status supervisorStatus
	if err := json.Unmarshal(b, &status); err != nil {
		t.Fatal(err)
	}
	if status.Running || status.LaunchesToday != 1 || status.LastLaunch == "" {
		t.Fatalf("status=%+v", status)
	}
	now = now.Add(supervisorLaunchTimeout)
	if err := s.tick(); err != nil {
		t.Fatal(err)
	}
	if launches != 1 || s.failures != 1 || s.nextLaunch.Sub(now) != 30*time.Second {
		t.Fatalf("launches=%d failures=%d backoff=%v", launches, s.failures, s.nextLaunch.Sub(now))
	}
}

func TestSupervisorHungNoteWithoutKill(t *testing.T) {
	mailbox, state, proc := t.TempDir(), t.TempDir(), t.TempDir()
	pidDir := filepath.Join(proc, "321")
	if err := os.Mkdir(pidDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pidDir, "cmdline"), []byte("StarRuptureGameSteam-Win64-Shipping.exe\x00"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mailbox, "hello.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(mailbox, "state.json")
	if err := os.WriteFile(path, []byte(`{"seq":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-4 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	s := &supervisor{mailbox: mailbox, stateDir: state, notes: filepath.Join(state, "notes.md"), procDir: proc, now: time.Now, launch: func() error { t.Fatal("launched"); return nil }, logf: func(string, ...any) {}}
	if err := s.tick(); err != nil {
		t.Fatal(err)
	}
	if err := s.tick(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(s.notes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), "[actions-needed]") != 1 {
		t.Fatalf("notes=%s", b)
	}
}
