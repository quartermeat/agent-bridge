package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	crewmatePollInterval = 150 * time.Millisecond
	crewmateRetry        = 5 * time.Second
	crewmateMaxLine      = 1 << 20
	crewmateInstructions = "You are the player's crewmate in StarRupture, talking through the in-game console. " +
		"Answer from the game tools: call them for any fact about the game, player, drone, or surroundings. " +
		"Never invent state. Say when a tool fails. Replies must be short: at most four console lines, " +
		"about 100 columns each, plain text, no markdown. You cannot act in the world yet; say so if asked. " +
		"Check game_notes for learned facts (controls, locations, recipes) before saying you don't know. " +
		"Convert Unreal centimetres to metres. Questions from the captain (from=\"captain\") are from another agent; be concise, numbers first, and cap replies at about 1200 characters."
)

type crewmateSay struct {
	V    int    `json:"v"`
	ID   string `json:"id"`
	Text string `json:"text"`
	From string `json:"from"`
}

// jsonlTail starts at EOF, retains incomplete lines and resets after truncation.
type jsonlTail struct {
	path    string
	offset  int64
	partial []byte
	started bool
}

func (t *jsonlTail) poll() ([][]byte, error) {
	f, err := os.Open(t.path)
	if errors.Is(err, os.ErrNotExist) {
		// A file created after startup has no old content to skip.
		t.started = true
		t.offset = 0
		t.partial = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !t.started {
		t.offset, t.started = st.Size(), true
		return nil, nil
	}
	if st.Size() < t.offset {
		t.offset = 0
		t.partial = nil
	}
	if st.Size() == t.offset {
		return nil, nil
	}
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return nil, err
	}
	t.offset += int64(len(b))
	b = append(t.partial, b...)
	var lines [][]byte
	for {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			break
		}
		if i > crewmateMaxLine {
			return nil, errors.New("mailbox line too large")
		}
		lines = append(lines, append([]byte(nil), b[:i]...))
		b = b[i+1:]
	}
	if len(b) > crewmateMaxLine {
		return nil, errors.New("mailbox line too large")
	}
	t.partial = append(t.partial[:0], b...)
	return lines, nil
}

func defaultCrewmateMailbox() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".steam/debian-installation/steamapps/common/StarRupture/StarRupture/Binaries/Win64/ue4ss/Mods/Crewmate/mailbox"), nil
}

func crewmateEntry(args []string) (result error) {
	parent := os.Getenv("AGENT_BRIDGE_CAPTAIN_JOB")
	stateDir := ""
	clean := make([]string, 0, len(args))
	angel := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--parent-job" && i+1 < len(args):
			i++
			parent = args[i]
		case strings.HasPrefix(arg, "--parent-job="):
			parent = strings.TrimPrefix(arg, "--parent-job=")
		case arg == "--state-dir" && i+1 < len(args):
			clean = append(clean, arg)
			i++
			stateDir = args[i]
			clean = append(clean, args[i])
		case strings.HasPrefix(arg, "--state-dir="):
			stateDir = strings.TrimPrefix(arg, "--state-dir=")
			clean = append(clean, arg)
		default:
			clean = append(clean, arg)
			angel = angel || arg == "--angel"
		}
	}
	if stateDir == "" {
		var err error
		stateDir, err = root()
		if err != nil {
			return err
		}
	}
	if err := os.Setenv("AGENT_BRIDGE_STATE_DIR", stateDir); err != nil {
		return err
	}
	parentJob, err := readJob(parent)
	if parent == "" || err != nil || parentJob.Role != "captain" || parentJob.Status != "running" || !alive(parentJob.WorkerPID, parentJob.WorkerStart) {
		return errors.New("only a running Captain can start a Crewmate EPM")
	}
	profiles, err := loadProfiles()
	if err != nil {
		return err
	}
	profile, ok := profiles["claude-deep"]
	if !ok || canonicalAgent(profile.Agent) != "claude" {
		return errors.New("claude-deep profile is unavailable for Crewmate EPM")
	}
	job, err := registerGameJob("crewmate", parent, stateDir, profile)
	if err != nil {
		return err
	}
	defer func() { result = finishGameJob(job, result) }()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if angel {
		return crewmateAngelCommand(clean, ctx)
	}
	return crewmateCommand(clean, ctx)
}

func crewmateCommand(args []string, ctx context.Context) error {
	if err := os.Chdir(os.Getenv("HOME")); err != nil {
		log.Printf("crewmate cwd recovery failed: %v", err)
		return err
	}
	f := flag.NewFlagSet("crewmate", flag.ContinueOnError)
	mailbox := f.String("mailbox", "", "Game mailbox directory")
	stateDir := f.String("state-dir", "", "Bridge state directory")
	notes := f.String("notes", "", "Shared Captain notes file")
	watch := f.Bool("watch", false, "Watch the explorer and start turns on triggers")
	watchEvery := f.Duration("watch-every", crewmateWatchEvery, "Shortest time between watch turns")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *watchEvery <= 0 {
		return errors.New("usage: agent-bridge crewmate [--mailbox DIR] [--state-dir DIR] [--notes PATH] [--watch [--watch-every 5m]]")
	}
	if *mailbox == "" {
		var err error
		*mailbox, err = defaultCrewmateMailbox()
		if err != nil {
			return err
		}
	}
	if *stateDir == "" {
		var err error
		*stateDir, err = root()
		if err != nil {
			return err
		}
	}
	if *notes == "" {
		*notes = defaultCaptainNotes(*stateDir)
	}
	if !*watch {
		return runCrewmate(ctx, *mailbox, *stateDir, crewmatePollInterval, log.Printf, *notes)
	}
	watcher, err := newCrewmateWatcher(*mailbox, *stateDir, *notes, false, *watchEvery, log.Printf)
	if err != nil {
		return err
	}
	return runCrewmateWatching(ctx, *mailbox, *stateDir, crewmatePollInterval, log.Printf, watcher, *notes)
}

func newCrewmateClaude(mailbox, stateDir string, notesPath ...string) (*voiceClaude, error) {
	workDir := filepath.Join(stateDir, "crewmate")
	if err := os.MkdirAll(workDir, 0700); err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	c := newVoiceClaude()
	profiles, err := loadProfiles()
	if err != nil {
		return nil, err
	}
	profile, ok := profiles["claude-deep"]
	if !ok || canonicalAgent(profile.Agent) != "claude" {
		return nil, errors.New("claude-deep profile is unavailable for Crewmate EPM")
	}
	c.stateErr = nil
	c.statePath = filepath.Join(stateDir, "crewmate", "claude-session-id")
	c.workDir = workDir
	notes := defaultCaptainNotes(stateDir)
	if len(notesPath) > 0 && notesPath[0] != "" {
		notes = notesPath[0]
	}
	c.commandArgs = []string{"-p", "--model", profile.Model, "--effort", profile.Effort, "--output-format", "json", "--strict-mcp-config",
		"--mcp-config=" + crewmateMCPConfig(self, mailbox, notes), "--tools=",
		"--allowed-tools=mcp__crewmate__*", "--permission-mode", "dontAsk",
		"--append-system-prompt", crewmateInstructions}
	return c, nil
}

func crewmateMCPConfig(self, mailbox, notes string) string {
	b, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"crewmate": map[string]any{
		"type": "stdio", "command": self, "args": []string{"crewmate-mcp", "--mailbox", mailbox, "--notes", notes},
	}}})
	return string(b)
}

func runCrewmate(ctx context.Context, mailbox, stateDir string, interval time.Duration, logf func(string, ...any), notesPath ...string) error {
	return runCrewmateWatching(ctx, mailbox, stateDir, interval, logf, nil, notesPath...)
}

// runCrewmateWatching is runCrewmate with an optional explorer watcher.
func runCrewmateWatching(ctx context.Context, mailbox, stateDir string, interval time.Duration, logf func(string, ...any), watcher *crewmateWatcher, notesPath ...string) error {
	claude, err := newCrewmateClaude(mailbox, stateDir, notesPath...)
	if err != nil {
		return err
	}
	captainClaude, err := newCrewmateClaude(mailbox, stateDir, notesPath...)
	if err != nil {
		return err
	}
	captainClaude.statePath = filepath.Join(stateDir, "crewmate", "claude-session-id-captain")
	return serveCrewmateSays(ctx, mailbox, claude, captainClaude, interval, logf, watcher)
}

// serveCrewmateSays is the crewmate's serial queue: player and captain says, and
// the watcher's turns between them.
func serveCrewmateSays(ctx context.Context, mailbox string, claude, captainClaude *voiceClaude, interval time.Duration, logf func(string, ...any), watcher *crewmateWatcher) error {
	if watcher != nil {
		watchCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			watcher.run(watchCtx, interval)
		}()
		defer func() { cancel(); <-done }()
	}
	tail := &jsonlTail{path: filepath.Join(mailbox, "say.jsonl")}
	missing := false
	for {
		if ctx.Err() != nil {
			return nil
		}
		st, err := os.Stat(mailbox)
		if err != nil || !st.IsDir() {
			if !missing {
				logf("crewmate mailbox unavailable; retrying")
				missing = true
				tail = &jsonlTail{path: filepath.Join(mailbox, "say.jsonl")}
			}
			if err := crewmatePause(ctx, crewmateRetry); err != nil {
				return nil
			}
			continue
		}
		if missing {
			logf("crewmate mailbox available")
			missing = false
		}
		lines, err := tail.poll()
		if err != nil {
			logf("crewmate mailbox read failed")
		} else {
			for _, line := range lines {
				var say crewmateSay
				if json.Unmarshal(line, &say) != nil || say.V != 1 || say.ID == "" || len(say.ID) > 128 || strings.ContainsAny(say.ID, "\r\n") || strings.TrimSpace(say.Text) == "" || len(say.Text) > 2000 {
					logf("crewmate say invalid; ignored")
					continue
				}
				selected := claude
				if say.From == "captain" {
					selected = captainClaude
				}
				if err := handleCrewmateSay(ctx, mailbox, selected, say, logf); err != nil {
					logf("crewmate reply write failed")
				}
			}
		}
		if watcher != nil {
			watcher.drain(ctx)
		}
		if err := crewmatePause(ctx, interval); err != nil {
			return nil
		}
	}
}

func crewmatePause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func handleCrewmateSay(ctx context.Context, mailbox string, claude *voiceClaude, say crewmateSay, logf func(string, ...any)) error {
	path := filepath.Join(mailbox, "reply.jsonl")
	if err := crewmateAppend(path, map[string]any{"v": 1, "id": say.ID, "kind": "status", "text": "thinking…"}); err != nil {
		return err
	}
	logf("crewmate agent turn start")
	prompt := say.Text
	if say.From == "captain" {
		prompt = "[captain asks] " + prompt
	}
	reply, err := claude.Reply(ctx, prompt)
	if err != nil {
		label := crewmateFailureLabel(err)
		logf("crewmate agent turn failed: %s", label)
		return crewmateAppend(path, map[string]any{"v": 1, "id": say.ID, "kind": "error", "text": label})
	}
	logf("crewmate agent turn complete")
	return crewmateAppend(path, map[string]any{"v": 1, "id": say.ID, "kind": "reply", "text": reply})
}

func crewmateFailureLabel(err error) string {
	var failure voiceFailure
	if errors.As(err, &failure) {
		return failure.code
	}
	return "agent turn failed"
}

func crewmateAppend(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > crewmateMaxLine {
		return fmt.Errorf("mailbox line too large")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > crewmateMaxLine {
		if err := f.Truncate(0); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	n, err := f.Write(append(b, '\n'))
	if err == nil && n != len(b)+1 {
		return io.ErrShortWrite
	}
	return err
}
