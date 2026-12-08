package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const captainInstructions = "You are the Captain playing StarRupture through the captain tools. Play well and safely. Observe the world, decide, and act. Prefer crewmate lookups over guessing; record every crewmate gap with note. Keep chat narration short. Never quit the game, change settings, or open menus that leave the world unless the goal requires it. Never save over or delete saves. Yield to human input."

func captainCommand(args []string) (result error) {
	if err := os.Chdir(os.Getenv("HOME")); err != nil {
		log.Printf("captain cwd recovery failed: %v", err)
		return err
	}
	f := flag.NewFlagSet("captain", flag.ContinueOnError)
	mailbox := f.String("mailbox", "", "Game mailbox directory")
	goal := f.String("goal", "Explore and make progress in StarRupture", "Standing goal")
	goalFile := f.String("goal-file", "", "Path to live standing goal")
	turns := f.Int("turns", 0, "Maximum turns (0 means unlimited)")
	notes := f.String("notes", "", "Captain notes file")
	interval := f.Duration("interval", 5*time.Second, "Minimum gap between turns")
	stateDir := f.String("state-dir", "", "Bridge state directory")
	noCrewmate := f.Bool("no-crewmate", false, "Run without the Crewmate EPM")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *turns < 0 || *interval < 0 {
		return errors.New("usage: agent-bridge captain [--mailbox DIR] [--goal TEXT] [--goal-file PATH] [--turns N] [--notes PATH] [--interval DURATION] [--state-dir DIR] [--no-crewmate]")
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
	if err := os.Setenv("AGENT_BRIDGE_STATE_DIR", *stateDir); err != nil {
		return err
	}
	job, err := registerGameJob("captain", "", *stateDir, Profile{})
	if err != nil {
		return err
	}
	defer func() { result = finishGameJob(job, result) }()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if !*noCrewmate {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		child := exec.Command(self, "crewmate", "--angel", "--watch", "--mailbox", *mailbox, "--notes", *notes, "--state-dir", *stateDir)
		child.Env = append(os.Environ(), "AGENT_BRIDGE_CAPTAIN_JOB="+job.ID)
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			return fmt.Errorf("start crewmate: %w", err)
		}
		childDone := make(chan error, 1)
		go func() { childDone <- child.Wait() }()
		defer func() {
			_ = child.Process.Signal(syscall.SIGTERM)
			select {
			case <-childDone:
			case <-time.After(3 * time.Second):
				_ = child.Process.Kill()
				<-childDone
			}
		}()
	}
	return runCaptain(ctx, *mailbox, *stateDir, *notes, *goal, *turns, *interval, log.Printf, *goalFile)
}

func registerGameJob(role, parent, stateDir string, profile Profile) (Job, error) {
	id := fmt.Sprintf("%s-%d", time.Now().UTC().Format("20060102T150405"), os.Getpid())
	dir := filepath.Join(stateDir, "jobs", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Job{}, err
	}
	now := time.Now().UTC()
	j := Job{ID: id, Name: role, Agent: "claude", Role: role, Profile: profile.Name, Model: profile.Model, Effort: profile.Effort, Cwd: os.Getenv("HOME"), Sandbox: "read-only", Launcher: "local", Status: "running", CreatedAt: now, WorkerPID: os.Getpid(), WorkerStart: processStart(os.Getpid())}
	if parent != "" {
		j.SpawnedBy = &Spawner{AgentID: parent, Provider: "claude"}
		j.Depth = 1
	}
	if err := writeJob(j); err != nil {
		return Job{}, err
	}
	return j, nil
}

func finishGameJob(j Job, runErr error) error {
	code := 0
	j.Status = "completed"
	if runErr != nil {
		code, j.Status, j.Error = 1, "failed", runErr.Error()
	}
	j.ExitCode = &code
	if err := writeJob(j); err != nil {
		return errors.Join(runErr, err)
	}
	return runErr
}

func captainMCPConfig(self, mailbox, notes, stateDir string) string {
	b, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"captain": map[string]any{
		"type": "stdio", "command": self, "args": []string{"captain-mcp", "--mailbox", mailbox, "--notes", notes, "--state-dir", stateDir},
	}}})
	return string(b)
}

func newCaptainClaude(mailbox, stateDir, notes string) (*voiceClaude, error) {
	workDir := filepath.Join(stateDir, "captain")
	if err := os.MkdirAll(workDir, 0700); err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	c := newVoiceClaude()
	c.stateErr = nil
	c.statePath = filepath.Join(stateDir, "captain", "claude-session-id")
	c.workDir = workDir
	c.timeout = 6 * time.Minute
	c.commandArgs = []string{"-p", "--output-format", "json", "--strict-mcp-config", "--mcp-config=" + captainMCPConfig(self, mailbox, notes, stateDir), "--tools=", "--allowed-tools=mcp__captain__*", "--permission-mode", "dontAsk", "--append-system-prompt", captainInstructions}
	return c, nil
}

func runCaptain(ctx context.Context, mailbox, stateDir, notes, goal string, maxTurns int, interval time.Duration, logf func(string, ...any), goalFiles ...string) error {
	defer func() { captainStreamEmit(stateDir, captainStreamTurn(stateDir), "stop", "Captain stopped") }()
	claude, err := newCaptainClaude(mailbox, stateDir, notes)
	if err != nil {
		captainStreamEmit(stateDir, 0, "error", err.Error())
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watchDone := make(chan struct{})
	defer close(watchDone)
	go func() {
		ticker := time.NewTicker(crewmatePollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-watchDone:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := os.Stat(filepath.Join(mailbox, "captain.stop")); err == nil {
					cancel()
					return
				}
			}
		}
	}()
	started := time.Now()
	for turn := 1; maxTurns == 0 || turn <= maxTurns; turn++ {
		if ctx.Err() != nil {
			return nil
		}
		if _, err := os.Stat(filepath.Join(mailbox, "captain.stop")); err == nil {
			logf("captain stop file found")
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			captainStreamEmit(stateDir, turn, "error", err.Error())
			return err
		}
		turnStart := time.Now()
		captainStreamSetTurn(stateDir, turn)
		captainStreamEmit(stateDir, turn, "turn_start", "Turn started")
		turnGoal := goal
		if len(goalFiles) > 0 && goalFiles[0] != "" {
			if b, err := os.ReadFile(goalFiles[0]); err == nil && len(b) <= 4096 && strings.TrimSpace(string(b)) != "" {
				turnGoal = strings.TrimSpace(string(b))
			}
		}
		prompt := fmt.Sprintf("Turn %d. Standing goal: %s. Elapsed time: %s. Observe, decide, act, then end the turn with one short log line. Use hold_ms ≥120 for keys; Escape closes UIs.", turn, turnGoal, time.Since(started).Round(time.Second))
		if learned, err := readGameNotes(notes, "", 40, 6<<10); err == nil && learned != "" {
			prompt += "\nWhat we've learned so far:\n" + learned
		}
		logf("captain turn %d start", turn)
		final, err := claude.Reply(ctx, prompt)
		if err != nil {
			label := crewmateFailureLabel(err)
			captainStreamEmit(stateDir, turn, "error", label)
			logf("captain turn %d failed: %s", turn, label)
			if label == "agent usage limit reached" {
				logf("captain stopped: agent usage limit reached")
				return nil
			}
			if ctx.Err() != nil {
				return nil
			}
		} else {
			line := strings.TrimSpace(final)
			if i := strings.LastIndexByte(line, '\n'); i >= 0 {
				line = strings.TrimSpace(line[i+1:])
			}
			if line != "" {
				if err := crewmateAppend(filepath.Join(mailbox, "reply.jsonl"), map[string]any{"v": 1, "kind": "captain", "text": line}); err != nil {
					captainStreamEmit(stateDir, turn, "error", err.Error())
					return err
				}
				captainStreamEmit(stateDir, turn, "log", line)
			}
			logf("captain turn %d complete", turn)
		}
		if maxTurns > 0 && turn >= maxTurns {
			return nil
		}
		gap := interval - time.Since(turnStart)
		if gap > 0 && crewmatePause(ctx, gap) != nil {
			return nil
		}
	}
	return nil
}
