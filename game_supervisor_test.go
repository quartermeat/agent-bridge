package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSupervisorRefocusRunner(t *testing.T) {
	var calls []string
	run := func(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil, nil
	}
	pause := func(_ context.Context, d time.Duration) error {
		calls = append(calls, "pause "+d.String())
		return nil
	}
	if err := supervisorRefocus(context.Background(), "starrupture-display2-wm", "123", run, pause); err != nil {
		t.Fatal(err)
	}
	want := []string{"systemctl --user restart starrupture-display2-wm", "pause 2s", "xdotool windowactivate --sync 123"}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls=%v", calls)
	}
}

func TestSupervisorNewWindowRefocusOnce(t *testing.T) {
	mailbox, state, proc := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(proc, "123"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "123", "cmdline"), []byte("StarRuptureGameSteam-Win64-Shipping.exe\x00"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	id, calls := "10", 0
	s := &supervisor{mailbox: mailbox, stateDir: state, procDir: proc, now: func() time.Time { return now }, logf: func(string, ...any) {}, findWindow: func() (string, error) { return id, nil }, refocusWindow: func(_ context.Context, got string) error {
		if got != id {
			t.Fatal(got)
		}
		calls++
		return nil
	}}
	for _, step := range []struct {
		delay time.Duration
		id    string
		want  int
	}{{0, "10", 0}, {9 * time.Second, "10", 0}, {time.Second, "10", 1}, {time.Second, "10", 1}, {0, "11", 1}, {10 * time.Second, "11", 2}} {
		now = now.Add(step.delay)
		id = step.id
		if err := s.tick(); err != nil {
			t.Fatal(err)
		}
		if calls != step.want {
			t.Fatalf("id=%s calls=%d want=%d", id, calls, step.want)
		}
	}
}

func TestSupervisorDirectProtonCommand(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "systemd-run"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	apps := filepath.Join(t.TempDir(), "steamapps")
	cmd, err := supervisorLaunchCommand("direct-proton", ":2", apps)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(bin, "systemd-run"), "--user", "--scope"}
	if len(cmd.Args) < 8 || cmd.Args[0] != want[0] || cmd.Args[1] != want[1] || cmd.Args[2] != want[2] || !strings.HasPrefix(cmd.Args[3], "--unit=starrupture-game-") || cmd.Args[4] != "--collect" || cmd.Args[5] != filepath.Join(apps, "common", "Proton - Experimental", "proton") || cmd.Args[6] != "run" {
		t.Fatalf("args=%q", cmd.Args)
	}
	env := map[string]string{}
	for _, item := range cmd.Env {
		parts := strings.SplitN(item, "=", 2)
		if len(parts) == 2 {
			env[parts[0]] = parts[1]
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"DISPLAY": ":2", "STEAM_COMPAT_DATA_PATH": filepath.Join(apps, "compatdata", "1631270"), "STEAM_COMPAT_CLIENT_INSTALL_PATH": filepath.Join(home, ".steam", "debian-installation"), "SteamAppId": "1631270", "SteamGameId": "1631270", "WINEDLLOVERRIDES": "dwmapi=n,b"} {
		if env[key] != value {
			t.Errorf("%s=%q, want %q", key, env[key], value)
		}
	}
}

func TestSupervisorSplashSpaceThrottleAndPawn(t *testing.T) {
	mailbox, state, proc := t.TempDir(), t.TempDir(), t.TempDir()
	pidDir := filepath.Join(proc, "123")
	if err := os.Mkdir(pidDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pidDir, "cmdline"), []byte("StarRuptureGameSteam-Win64-Shipping.exe\x00"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mailbox, "hello.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	calls, hasPawn := 0, false
	s := &supervisor{mailbox: mailbox, stateDir: state, procDir: proc, now: func() time.Time { return now }, logf: func(string, ...any) {}, pawn: func() bool { return hasPawn }, splashSpace: func() error { calls++; return nil }, status: supervisorStatus{LastLaunch: now.Add(-61 * time.Second).Format(time.RFC3339)}}
	for _, step := range []struct {
		advance time.Duration
		pawn    bool
		want    int
	}{{0, false, 1}, {10 * time.Second, false, 1}, {20 * time.Second, false, 2}, {30 * time.Second, true, 2}} {
		now = now.Add(step.advance)
		hasPawn = step.pawn
		if err := s.tick(); err != nil {
			t.Fatal(err)
		}
		if calls != step.want {
			t.Fatalf("calls=%d want=%d", calls, step.want)
		}
	}
}

func TestSupervisorDisplayBackoff(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	launches := 0
	s := &supervisor{mailbox: t.TempDir(), stateDir: t.TempDir(), notes: filepath.Join(t.TempDir(), "notes"), procDir: t.TempDir(), now: func() time.Time { return now }, launch: func() error { launches++; return nil }, displayReady: func() error { return errors.New("offline") }, logf: func(string, ...any) {}}
	if err := s.tick(); err != nil {
		t.Fatal(err)
	}
	if launches != 0 || s.failures != 1 || s.nextLaunch.Sub(now) != 30*time.Second {
		t.Fatalf("launches=%d failures=%d retry=%v", launches, s.failures, s.nextLaunch)
	}
}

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
