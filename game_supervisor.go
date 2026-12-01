package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	supervisorPoll           = 10 * time.Second
	supervisorHeartbeatStale = 3 * time.Minute
	supervisorLaunchTimeout  = 5 * time.Minute
)

type supervisorStatus struct {
	Running       bool   `json:"running"`
	PID           int    `json:"pid"`
	HeartbeatAgeS int64  `json:"heartbeat_age_s"`
	LastLaunch    string `json:"last_launch"`
	LaunchesToday int    `json:"launches_today"`
}

type supervisor struct {
	mailbox, stateDir, notes, procDir string
	killHung                          bool
	now                               func() time.Time
	launch                            func() error
	displayReady                      func() error
	launchMode                        string
	pawn                              func() bool
	splashSpace                       func() error
	lastSplash                        time.Time
	logf                              func(string, ...any)
	status                            supervisorStatus
	lastHeartbeat                     time.Time
	lastSignature                     string
	launchDeadline, nextLaunch        time.Time
	failures                          int
	notedHung                         bool
	killedHung                        bool
	windowID                          string
	windowSeen                        time.Time
	windowFocused                     bool
	findWindow                        func() (string, error)
	refocusWindow                     func(context.Context, string) error
}

func gameSupervisorCommand(args []string) error {
	statusOnly := len(args) > 0 && args[0] == "status"
	if statusOnly {
		args = args[1:]
	}
	f := flag.NewFlagSet("game-supervisor", flag.ContinueOnError)
	mailbox := f.String("mailbox", "", "Game mailbox directory")
	stateDir := f.String("state-dir", "", "Bridge state directory")
	notes := f.String("notes", "", "Shared Captain notes file")
	killHung := f.Bool("kill-hung", false, "Terminate a hung game process before relaunching")
	display := f.String("display", "", "X display for the game (for example :2)")
	wmUnit := f.String("wm-unit", "starrupture-display2-wm", "User window-manager unit to restart on a new game window (empty disables)")
	launchMode := f.String("launch", "steam", "Launch method: steam or direct-proton")
	steamapps := f.String("steamapps", "", "Steam apps directory for direct Proton launch")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("usage: agent-bridge game-supervisor [status] [--mailbox DIR] [--state-dir DIR] [--notes PATH] [--kill-hung]")
	}
	if *launchMode != "steam" && *launchMode != "direct-proton" {
		return errors.New("invalid game launch method")
	}
	if *steamapps == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*steamapps = filepath.Join(home, ".steam", "debian-installation", "steamapps")
	}
	var err error
	if *mailbox == "" {
		*mailbox, err = defaultCrewmateMailbox()
		if err != nil {
			return err
		}
	}
	if *stateDir == "" {
		*stateDir, err = root()
		if err != nil {
			return err
		}
	}
	if *notes == "" {
		*notes = defaultCaptainNotes(*stateDir)
	}
	path := filepath.Join(*stateDir, "game-supervisor", "status.json")
	if statusOnly {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !json.Valid(b) {
			return errors.New("invalid supervisor status")
		}
		_, err = os.Stdout.Write(b)
		return err
	}
	s := &supervisor{mailbox: *mailbox, stateDir: *stateDir, notes: *notes, procDir: "/proc", killHung: *killHung, now: time.Now, logf: log.Printf, launchMode: *launchMode}
	if *display != "" {
		s.displayReady = func() error { return supervisorDisplayReady(*display) }
		runner, err := captainInputDisplay(*display, false)
		if err != nil {
			return err
		}
		s.findWindow = func() (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			return captainWindow(ctx, runner)
		}
		if *wmUnit != "" {
			s.refocusWindow = func(ctx context.Context, id string) error {
				return supervisorRefocus(ctx, *wmUnit, id, runner, crewmatePause)
			}
		}
		s.pawn = func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			result := mailboxCallGame(ctx, s.mailbox, "player_state", nil, 4*time.Second)
			if bad, _ := result["isError"].(bool); bad {
				return false
			}
			body, ok := explorerText(result)
			if !ok {
				return false
			}
			var state struct {
				Loc json.RawMessage `json:"loc"`
			}
			if json.Unmarshal([]byte(body), &state) != nil {
				return false
			}
			_, hasPawn := explorerPointFrom(state.Loc, 100)
			return hasPawn
		}
		s.splashSpace = func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			return captainInput(ctx, runner, nil, "key", map[string]any{"key": "space", "hold_ms": float64(500)})
		}
	}
	s.launch = func() error {
		cmd, err := supervisorLaunchCommand(*launchMode, *display, *steamapps)
		if err != nil {
			return err
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &s.status)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	for {
		if err := s.tick(); err != nil {
			s.logf("game supervisor: %v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(supervisorPoll):
		}
	}
}

func (s *supervisor) tick() error {
	now := s.now()
	pid, err := supervisorGamePID(s.procDir)
	if err != nil {
		return err
	}
	age, signature, mainMenu, heartbeatErr := supervisorHeartbeat(s.mailbox, now)
	if heartbeatErr != nil && !errors.Is(heartbeatErr, os.ErrNotExist) {
		s.logf("game supervisor heartbeat: %v", heartbeatErr)
	}
	if age < 0 {
		if hello, err := os.Stat(filepath.Join(s.mailbox, "hello.json")); err == nil {
			age = now.Sub(hello.ModTime())
		}
	}
	if signature != "" && signature != s.lastSignature {
		s.lastHeartbeat = now
		s.lastSignature = signature
		s.notedHung = false
		s.killedHung = false
	}
	if !s.lastHeartbeat.IsZero() && (age < 0 || now.Sub(s.lastHeartbeat) > age) {
		age = now.Sub(s.lastHeartbeat)
	}
	if pid != 0 && !s.launchDeadline.IsZero() && signature != "" && age <= supervisorPoll*2 && s.lastHeartbeat.After(s.statusLaunchTime()) {
		s.launchDeadline = time.Time{}
		s.failures = 0
		s.logf("game supervisor: heartbeat established")
	}
	if !s.launchDeadline.IsZero() && !now.Before(s.launchDeadline) {
		s.failures++
		s.nextLaunch = now.Add(supervisorBackoff(s.failures))
		s.launchDeadline = time.Time{}
		s.logf("game supervisor: heartbeat did not arrive; retry after %s", s.nextLaunch.Format(time.RFC3339))
	}
	paused := supervisorExists(filepath.Join(s.stateDir, "game-supervisor", "paused")) || supervisorExists(filepath.Join(s.mailbox, "captain.stop"))
	if pid != 0 && !paused && s.pawn != nil && s.splashSpace != nil && supervisorExists(filepath.Join(s.mailbox, "hello.json")) &&
		!s.statusLaunchTime().IsZero() && now.Sub(s.statusLaunchTime()) > time.Minute &&
		(s.lastSplash.IsZero() || now.Sub(s.lastSplash) >= 30*time.Second) {
		if !s.pawn() {
			s.lastSplash = now
			if err := s.splashSpace(); err != nil {
				s.logf("game supervisor splash Space failed: %v", err)
			}
		}
	}
	if pid != 0 && s.findWindow != nil && s.refocusWindow != nil {
		id, err := s.findWindow()
		if err == nil && id != "" {
			if id != s.windowID {
				s.windowID, s.windowSeen, s.windowFocused = id, now, false
			} else if !s.windowFocused && now.Sub(s.windowSeen) >= 10*time.Second {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				err = s.refocusWindow(ctx, id)
				cancel()
				if err != nil {
					s.logf("game supervisor refocus: %v", err)
				} else {
					s.windowFocused = true
				}
			}
		}
	} else if pid == 0 {
		s.windowID, s.windowSeen, s.windowFocused = "", time.Time{}, false
	}
	if pid != 0 && age > supervisorHeartbeatStale && supervisorExists(filepath.Join(s.mailbox, "hello.json")) && !mainMenu {
		if !s.notedHung {
			s.logf("game supervisor: game heartbeat stale for %s (pid %d)", age.Round(time.Second), pid)
			if err := explorerAppend(s.notes, fmt.Appendf(nil, "- %s [actions-needed] StarRupture heartbeat stale for %s (pid %d); check the game", now.Format(time.RFC3339), age.Round(time.Second), pid)); err != nil {
				s.logf("game supervisor note: %v", err)
			} else {
				s.notedHung = true
			}
		}
		if s.killHung && !s.killedHung && !paused {
			if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
				s.logf("game supervisor kill: %v", err)
			} else {
				s.killedHung = true
				s.logf("game supervisor: terminated hung game pid %d", pid)
			}
		}
	}
	if pid == 0 && !paused && s.launchDeadline.IsZero() && !now.Before(s.nextLaunch) {
		if s.displayReady != nil {
			if err := s.displayReady(); err != nil {
				s.failures++
				s.nextLaunch = now.Add(supervisorBackoff(s.failures))
				s.logf("game supervisor display unavailable: %v; retry after %s", err, s.nextLaunch.Format(time.RFC3339))
				return s.writeStatus()
			}
		}
		if err := os.MkdirAll(s.mailbox, 0700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(s.mailbox, "autostart.flag"), []byte(now.Format(time.RFC3339)+"\n"), 0600); err != nil {
			return err
		}
		if err := s.launch(); err != nil {
			s.failures++
			s.nextLaunch = now.Add(supervisorBackoff(s.failures))
			s.logf("game supervisor launch failed: %v; retry after %s", err, s.nextLaunch.Format(time.RFC3339))
		} else {
			if day, _ := time.Parse(time.RFC3339, s.status.LastLaunch); day.Format("2006-01-02") != now.Format("2006-01-02") {
				s.status.LaunchesToday = 0
			}
			s.status.LastLaunch = now.Format(time.RFC3339)
			s.status.LaunchesToday++
			s.lastSplash = time.Time{}
			s.launchDeadline = now.Add(supervisorLaunchTimeout)
			s.logf("game supervisor: launched StarRupture via %s", s.launchMode)
		}
	}
	s.status.Running = pid != 0
	s.status.PID = pid
	s.status.HeartbeatAgeS = -1
	if age >= 0 {
		s.status.HeartbeatAgeS = int64(age.Seconds())
	}
	return s.writeStatus()
}

func supervisorRefocus(ctx context.Context, unit, id string, run captainCommandRunner, pause func(context.Context, time.Duration) error) error {
	if unit == "" || strings.ContainsAny(unit, "/\x00\r\n") || id == "" {
		return errors.New("invalid refocus target")
	}
	if out, err := run(ctx, nil, "systemctl", "--user", "restart", unit); err != nil {
		return fmt.Errorf("restart %s: %w: %s", unit, err, strings.TrimSpace(string(out)))
	}
	if err := pause(ctx, 2*time.Second); err != nil {
		return err
	}
	_, err := run(ctx, nil, "xdotool", "windowactivate", "--sync", id)
	return err
}

func supervisorDisplayReady(display string) error {
	if display == "" {
		return nil
	}
	if strings.ContainsAny(display, "/\x00\r\n") || !strings.HasPrefix(display, ":") {
		return errors.New("invalid X display")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "xdpyinfo", "-display", display)
	if err := cmd.Run(); err == nil {
		return nil
	}
	num := strings.TrimPrefix(strings.Split(display, ".")[0], ":")
	if num != "" && supervisorExists(filepath.Join("/tmp/.X11-unix", "X"+num)) {
		return nil
	}
	return fmt.Errorf("X display %s is not ready", display)
}

func supervisorLaunchCommand(mode, display, steamapps string) (*exec.Cmd, error) {
	var cmd *exec.Cmd
	switch mode {
	case "steam":
		cmd = exec.Command("steam", "steam://rungameid/1631270")
	case "direct-proton":
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		client := filepath.Join(home, ".steam", "debian-installation")
		game := filepath.Join(steamapps, "common", "StarRupture", "StarRupture", "Binaries", "Win64", "StarRuptureGameSteam-Win64-Shipping.exe")
		cmd = exec.Command(filepath.Join(steamapps, "common", "Proton - Experimental", "proton"), "run", game)
		cmd.Env = append(os.Environ(), "STEAM_COMPAT_DATA_PATH="+filepath.Join(steamapps, "compatdata", "1631270"), "STEAM_COMPAT_CLIENT_INSTALL_PATH="+client, "SteamAppId=1631270", "SteamGameId=1631270", "WINEDLLOVERRIDES=dwmapi=n,b")
	default:
		return nil, errors.New("invalid game launch method")
	}
	if display != "" {
		env := cmd.Env
		if env == nil {
			env = os.Environ()
		}
		filtered := make([]string, 0, len(env)+1)
		for _, item := range env {
			if !strings.HasPrefix(item, "DISPLAY=") {
				filtered = append(filtered, item)
			}
		}
		cmd.Env = append(filtered, "DISPLAY="+display)
	}
	if mode == "direct-proton" {
		if systemdRun, err := exec.LookPath("systemd-run"); err == nil {
			cmd = supervisorScopeCommand(cmd, systemdRun, time.Now())
		}
	}
	return cmd, nil
}

func supervisorScopeCommand(game *exec.Cmd, systemdRun string, now time.Time) *exec.Cmd {
	args := append([]string{"--user", "--scope", "--unit=starrupture-game-" + strconv.FormatInt(now.UnixNano(), 10), "--collect", game.Path}, game.Args[1:]...)
	scope := exec.Command(systemdRun, args...)
	scope.Env = game.Env
	return scope
}

func (s *supervisor) statusLaunchTime() time.Time {
	t, _ := time.Parse(time.RFC3339, s.status.LastLaunch)
	return t
}

func supervisorBackoff(failures int) time.Duration {
	d := 30 * time.Second
	for i := 1; i < failures && d < 30*time.Minute; i++ {
		d *= 2
	}
	if d > 30*time.Minute {
		d = 30 * time.Minute
	}
	return d
}

func supervisorExists(path string) bool { _, err := os.Stat(path); return err == nil }

func supervisorGamePID(procDir string) (int, error) {
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return 0, err
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(procDir, entry.Name(), "cmdline"))
		if err != nil {
			continue
		}
		for _, arg := range strings.Split(string(b), "\x00") {
			if strings.Contains(strings.ToLower(filepath.Base(arg)), "starrupturegamesteam-win64-shipping.exe") {
				return pid, nil
			}
		}
	}
	return 0, nil
}

// A changed mtime or state sequence/timestamp counts as a new mod heartbeat.
func supervisorHeartbeat(mailbox string, now time.Time) (time.Duration, string, bool, error) {
	path := filepath.Join(mailbox, "state.json")
	info, err := os.Stat(path)
	if err != nil {
		return -1, "", false, err
	}
	f, err := os.Open(path)
	if err != nil {
		return -1, "", false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return -1, "", false, err
	}
	var state struct {
		Seq        json.RawMessage `json:"seq"`
		T          json.RawMessage `json:"t"`
		MainMenu   bool            `json:"main_menu"`
		InMainMenu bool            `json:"in_main_menu"`
		Screen     string          `json:"screen"`
	}
	if err := json.Unmarshal(b, &state); err != nil {
		return -1, "", false, err
	}
	signature := fmt.Sprintf("%d:%d:%s:%s", info.ModTime().UnixNano(), info.Size(), state.Seq, state.T)
	age := now.Sub(info.ModTime())
	if age < 0 {
		age = 0
	}
	return age, signature, state.MainMenu || state.InMainMenu || strings.EqualFold(state.Screen, "main_menu"), nil
}

func (s *supervisor) writeStatus() error {
	dir := filepath.Join(s.stateDir, "game-supervisor")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.status, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(dir, ".status-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, "status.json"))
}
