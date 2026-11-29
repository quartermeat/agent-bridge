package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const captainInstructions = "You are the Captain playing StarRupture through the captain tools. Play well and safely. Observe the world, decide, and act. Prefer crewmate lookups over guessing; record every crewmate gap with note. Keep chat narration short. Never quit the game, change settings, or open menus that leave the world unless the goal requires it. Never save over or delete saves. Yield to human input."

func captainCommand(args []string) error {
	f := flag.NewFlagSet("captain", flag.ContinueOnError)
	mailbox := f.String("mailbox", "", "Game mailbox directory")
	goal := f.String("goal", "Explore and make progress in StarRupture", "Standing goal")
	turns := f.Int("turns", 0, "Maximum turns (0 means unlimited)")
	notes := f.String("notes", "", "Captain notes file")
	interval := f.Duration("interval", 5*time.Second, "Minimum gap between turns")
	stateDir := f.String("state-dir", "", "Bridge state directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *turns < 0 || *interval < 0 {
		return errors.New("usage: agent-bridge captain [--mailbox DIR] [--goal TEXT] [--turns N] [--notes PATH] [--interval DURATION] [--state-dir DIR]")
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
		*notes = filepath.Join(*stateDir, "captain", "notes.md")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return runCaptain(ctx, *mailbox, *stateDir, *notes, *goal, *turns, *interval, log.Printf)
}

func captainMCPConfig(self, mailbox, notes, stateDir string) string {
	b, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"captain": map[string]any{
		"type": "stdio", "command": self, "args": []string{"captain-mcp", "--mailbox", mailbox, "--notes", notes, "--state-dir", stateDir},
	}}})
	return string(b)
}

func newCaptainClaude(mailbox, stateDir, notes string) (*voiceClaude, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	c := newVoiceClaude()
	c.stateErr = nil
	c.statePath = filepath.Join(stateDir, "captain", "claude-session-id")
	c.timeout = 6 * time.Minute
	c.commandArgs = []string{"-p", "--output-format", "json", "--strict-mcp-config", "--mcp-config=" + captainMCPConfig(self, mailbox, notes, stateDir), "--tools=", "--allowed-tools=mcp__captain__*", "--permission-mode", "dontAsk", "--append-system-prompt", captainInstructions}
	return c, nil
}

func runCaptain(ctx context.Context, mailbox, stateDir, notes, goal string, maxTurns int, interval time.Duration, logf func(string, ...any)) error {
	defer captainStreamEmit(stateDir, captainStreamTurn(stateDir), "stop", "Captain stopped")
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
		prompt := fmt.Sprintf("Turn %d. Standing goal: %s. Elapsed time: %s. Observe, decide, act, then end the turn with one short log line.", turn, goal, time.Since(started).Round(time.Second))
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
