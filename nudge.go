package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type nudgeConfig struct {
	status, stateDir, to, claudeBin, claudeModel                                   string
	interval, idleAfter, repokeEvery, lineWorkingGrace, tickFrozen, stale, timeout time.Duration
	workingPhases                                                                  map[string]bool
	minLabs                                                                        int
	dryRun, recovery                                                               bool
	pilotActions, pilotUnit                                                        string
	unitState                                                                      func(string) string
}

type nudgeSource struct {
	Phase      string      `json:"phase"`
	Detail     string      `json:"detail"`
	ObservedAt time.Time   `json:"observed_at"`
	GameTick   json.Number `json:"game_tick"`
}

type nudgeStatus struct {
	CheckedAt      time.Time  `json:"checked_at"`
	Phase          string     `json:"phase"`
	Idle           bool       `json:"idle"`
	IdleSince      *time.Time `json:"idle_since"`
	Reasons        []string   `json:"reasons"`
	LastPokeAt     *time.Time `json:"last_poke_at"`
	LastPokeOK     bool       `json:"last_poke_ok"`
	PokesToday     int        `json:"pokes_today"`
	LastError      string     `json:"last_error"`
	SourceError    bool       `json:"source_error,omitempty"`
	Tick           string     `json:"tick,omitempty"`
	TickSince      *time.Time `json:"tick_since,omitempty"`
	LowLabsSince   *time.Time `json:"low_labs_since,omitempty"`
	PokesDate      string     `json:"pokes_date,omitempty"`
	PokedInStretch bool       `json:"poked_in_stretch,omitempty"`
}

type nudgeEvent struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Phase   string    `json:"phase"`
	Reasons []string  `json:"reasons,omitempty"`
	OK      bool      `json:"ok"`
	Error   string    `json:"error,omitempty"`
}

type nudgeRunner func(context.Context, string, string, string) error

var nudgeLabsBefore = regexp.MustCompile(`(?i)\b(\d+)\s+labs?\b`)
var nudgeLabsAfter = regexp.MustCompile(`(?i)\blabs?\s+(\d+)\b`)

func nudgeCommand(args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	c := nudgeConfig{workingPhases: make(map[string]bool)}
	f := flag.NewFlagSet("nudge", flag.ContinueOnError)
	f.StringVar(&c.status, "status", filepath.Join(home, ".local/state/factorio-victory-epm/status.json"), "Factorio EPM status file")
	f.StringVar(&c.stateDir, "state-dir", filepath.Join(home, ".local/state/agent-bridge/nudge"), "watchdog state directory")
	f.StringVar(&c.to, "to", "agent-bridge-39", "owner session")
	f.StringVar(&c.claudeBin, "claude-bin", "claude", "Claude executable")
	f.StringVar(&c.claudeModel, "claude-model", "claude-haiku-5-5", "Claude model for pokes")
	f.DurationVar(&c.interval, "interval", 2*time.Minute, "check interval")
	f.DurationVar(&c.idleAfter, "idle-after", 4*time.Minute, "sustained idle before poke")
	f.DurationVar(&c.repokeEvery, "repoke-every", 20*time.Minute, "minimum interval between pokes")
	f.DurationVar(&c.lineWorkingGrace, "line-working-grace", 10*time.Minute, "time below minimum labs")
	f.DurationVar(&c.tickFrozen, "tick-frozen", 5*time.Minute, "unchanged game tick time")
	f.DurationVar(&c.stale, "stale", 10*time.Minute, "maximum source age")
	f.DurationVar(&c.timeout, "timeout", 3*time.Minute, "Claude command timeout")
	f.IntVar(&c.minLabs, "min-labs", 12, "minimum line labs")
	f.BoolVar(&c.dryRun, "dry-run", false, "record intended messages without running Claude")
	f.BoolVar(&c.recovery, "recovery", true, "send one recovery message after a poke")
	f.StringVar(&c.pilotActions, "pilot-actions", "", "pilot actions.jsonl; when set, liveness comes from its newest entry and --pilot-unit instead of --status")
	f.StringVar(&c.pilotUnit, "pilot-unit", "factorio-pilot", "systemd user unit of the pilot (pilot mode)")
	phases := f.String("working-phases", "observing-action,host-plan-running,action-prepared,action-accepted,action-complete,line-working", "comma-separated working phases")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fmt.Errorf("nudge: unexpected arguments: %v", f.Args())
	}
	if c.interval <= 0 || c.idleAfter < 0 || c.repokeEvery <= 0 || c.lineWorkingGrace < 0 || c.tickFrozen <= 0 || c.stale <= 0 || c.timeout <= 0 || c.minLabs < 0 {
		return errors.New("nudge: invalid duration or lab limit")
	}
	for _, p := range strings.Split(*phases, ",") {
		if p = strings.TrimSpace(p); p != "" {
			c.workingPhases[p] = true
		}
	}
	if len(c.workingPhases) == 0 || c.to == "" || c.claudeBin == "" || c.claudeModel == "" {
		return errors.New("nudge: working phases, destination, Claude executable and model are required")
	}
	if c.pilotActions != "" {
		c.workingPhases["pilot-active"] = true
		c.unitState = nudgeUnitState
	}
	w, err := newNudgeWatch(c, time.Now, nudgeExec)
	if err != nil {
		return err
	}
	for {
		if err := w.cycle(); err != nil {
			fmt.Fprintln(os.Stderr, "nudge:", err)
		}
		time.Sleep(c.interval)
	}
}

type nudgeWatch struct {
	c   nudgeConfig
	now func() time.Time
	run nudgeRunner
	s   nudgeStatus
}

func newNudgeWatch(c nudgeConfig, now func() time.Time, run nudgeRunner) (*nudgeWatch, error) {
	w := &nudgeWatch{c: c, now: now, run: run}
	b, err := os.ReadFile(filepath.Join(c.stateDir, "status.json"))
	if err == nil {
		if e := json.Unmarshal(b, &w.s); e != nil {
			return nil, fmt.Errorf("nudge state: %w", e)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return w, nil
}

func nudgeExec(ctx context.Context, bin, model, prompt string) error {
	cmd := exec.CommandContext(ctx, bin, "-p", "--output-format", "json", "--model", model, "--allowedTools", "SendMessage,ListAgents", "--", prompt)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("claude: %w: %s", err, strings.TrimSpace(string(out)))
	}
	var result struct {
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return fmt.Errorf("claude response: %w", err)
	}
	if result.IsError {
		return fmt.Errorf("claude response: %s", result.Result)
	}
	return nil
}

func nudgeUnitState(unit string) string {
	out, _ := exec.Command("systemctl", "--user", "is-active", unit).Output()
	if st := strings.TrimSpace(string(out)); st != "" {
		return st
	}
	return "unknown"
}

// nudgePilotSource derives liveness from the pilot's newest action entry and
// its systemd unit state. ObservedAt is the newest action time, so --stale
// measures how long the pilot has gone without acting.
func nudgePilotSource(path, unit string, unitState func(string) string) (nudgeSource, error) {
	var src nudgeSource
	b, err := os.ReadFile(path)
	if err != nil {
		return src, err
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	var last struct {
		T    string   `json:"t"`
		Args []string `json:"args"`
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if json.Unmarshal([]byte(lines[i]), &last) == nil && last.T != "" {
			break
		}
		last.T = ""
	}
	if last.T == "" {
		return src, errors.New("pilot actions: no timestamped entry")
	}
	t, err := time.Parse("2006-01-02T15:04:05-0700", last.T)
	if err != nil {
		if t, err = time.Parse(time.RFC3339, last.T); err != nil {
			return src, fmt.Errorf("pilot actions time: %w", err)
		}
	}
	src.ObservedAt = t
	st := "unknown"
	if unitState != nil {
		st = unitState(unit)
	}
	if st == "active" {
		src.Phase = "pilot-active"
	} else {
		src.Phase = "pilot-unit-" + st
	}
	action := strings.Join(last.Args, " ")
	if len(action) > 120 {
		action = action[:120]
	}
	src.Detail = fmt.Sprintf("last pilot action %s: %s", last.T, action)
	return src, nil
}

func nudgeLabCount(detail string) (int, bool) {
	m := nudgeLabsBefore.FindStringSubmatch(detail)
	if m == nil {
		m = nudgeLabsAfter.FindStringSubmatch(detail)
	}
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

func (w *nudgeWatch) cycle() error {
	now := w.now()
	s := &w.s
	s.CheckedAt = now
	if s.PokesDate != now.Format("2006-01-02") {
		s.PokesDate = now.Format("2006-01-02")
		s.PokesToday = 0
	}
	var src nudgeSource
	var readErr error
	if w.c.pilotActions != "" {
		src, readErr = nudgePilotSource(w.c.pilotActions, w.c.pilotUnit, w.c.unitState)
	} else {
		var b []byte
		b, readErr = os.ReadFile(w.c.status)
		if readErr == nil {
			readErr = json.Unmarshal(b, &src)
		}
	}
	reasons := make([]string, 0, 4)
	if readErr != nil {
		src.Phase = "unavailable"
		reasons = append(reasons, "status unavailable")
		s.LastError = readErr.Error()
		s.SourceError = true
	} else if s.SourceError {
		s.LastError = ""
		s.SourceError = false
	}
	s.Phase = src.Phase
	if !w.c.workingPhases[src.Phase] {
		reasons = append(reasons, "phase not working")
	}
	if readErr == nil {
		if src.ObservedAt.IsZero() || now.Sub(src.ObservedAt) > w.c.stale {
			reasons = append(reasons, "status stale")
		}
		tick := src.GameTick.String()
		if tick == "" || tick == "null" {
			s.Tick = ""
			s.TickSince = nil
		} else {
			if tick != s.Tick || s.TickSince == nil || s.TickSince.After(now) {
				s.Tick = tick
				t := now
				s.TickSince = &t
			}
			if now.Sub(*s.TickSince) >= w.c.tickFrozen {
				reasons = append(reasons, "game tick frozen")
			}
		}
		if src.Phase == "line-working" {
			if n, ok := nudgeLabCount(src.Detail); ok && n < w.c.minLabs {
				if s.LowLabsSince == nil || s.LowLabsSince.After(now) {
					t := now
					s.LowLabsSince = &t
				}
				if now.Sub(*s.LowLabsSince) >= w.c.lineWorkingGrace {
					reasons = append(reasons, fmt.Sprintf("line has %d labs (minimum %d)", n, w.c.minLabs))
				}
			} else {
				s.LowLabsSince = nil
			}
		} else {
			s.LowLabsSince = nil
		}
	}
	s.Reasons = reasons
	s.Idle = len(reasons) > 0
	if s.Idle {
		if s.IdleSince == nil || s.IdleSince.After(now) {
			t := now
			s.IdleSince = &t
			s.PokedInStretch = false
		}
		if now.Sub(*s.IdleSince) >= w.c.idleAfter && (s.LastPokeAt == nil || !s.PokedInStretch || now.Sub(*s.LastPokeAt) >= w.c.repokeEvery) {
			mins := int(now.Sub(*s.IdleSince).Minutes())
			message := fmt.Sprintf("Factorio crew idle %d min: %s\nDetail: %s\nGame tick: %s\nIdle reasons: %s\nGet the crew working again.", mins, src.Phase, src.Detail, src.GameTick.String(), strings.Join(reasons, ", "))
			w.send(now, "poke", src.Phase, reasons, message)
			s.PokedInStretch = true
		}
	} else {
		if s.PokedInStretch && w.c.recovery {
			w.send(now, "recovery", src.Phase, nil, "Factorio crew working again: "+src.Phase+". Game tick: "+src.GameTick.String())
		}
		s.IdleSince = nil
		s.PokedInStretch = false
	}
	return w.save()
}

func (w *nudgeWatch) send(now time.Time, kind, phase string, reasons []string, message string) {
	prompt := fmt.Sprintf("Send ONE cross-session message to %s using SendMessage. Its exact content is:\n%s\nDo nothing else.", w.c.to, message)
	var err error
	if !w.c.dryRun {
		ctx, cancel := context.WithTimeout(context.Background(), w.c.timeout)
		defer cancel()
		err = w.run(ctx, w.c.claudeBin, w.c.claudeModel, prompt)
	}
	if kind == "poke" {
		w.s.LastPokeAt = &now
		w.s.LastPokeOK = err == nil && !w.c.dryRun
		if !w.c.dryRun {
			w.s.PokesToday++
		}
	}
	eventError := ""
	if err != nil {
		eventError = err.Error()
	}
	w.s.LastError = eventError
	w.s.SourceError = false
	eventKind := kind
	if w.c.dryRun {
		eventKind = "dry-run-" + kind
	}
	if e := w.appendEvent(nudgeEvent{At: now, Kind: eventKind, Phase: phase, Reasons: reasons, OK: err == nil && !w.c.dryRun, Error: eventError}); e != nil {
		w.s.LastError = e.Error()
	}
}

func (w *nudgeWatch) appendEvent(e nudgeEvent) error {
	if err := os.MkdirAll(w.c.stateDir, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(w.c.stateDir, "events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(e)
}

func (w *nudgeWatch) save() error {
	if err := os.MkdirAll(w.c.stateDir, 0700); err != nil {
		return err
	}
	path := filepath.Join(w.c.stateDir, "status.json")
	f, err := os.CreateTemp(w.c.stateDir, ".status-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if err := json.NewEncoder(f).Encode(w.s); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
