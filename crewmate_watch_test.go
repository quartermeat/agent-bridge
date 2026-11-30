package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func watchTestNames(triggers []crewmateTrigger) string {
	var keys []string
	for _, t := range triggers {
		keys = append(keys, t.Key)
	}
	return strings.Join(keys, ",")
}

func TestWatchRoutineTriggers(t *testing.T) {
	streaks := map[string]int{}
	feed := func(name string, ok bool, reason string) string {
		return watchTestNames(crewmateRoutineTriggers(streaks, explorerRoutineLog{Name: name, RoutineResult: RoutineResult{OK: ok, Reason: reason}}))
	}
	for i, step := range []struct {
		name         string
		ok           bool
		reason, want string
	}{
		{"eat", false, "x", ""},
		{"explore_frontier", true, "cell visited", ""},
		{"eat", false, "x", ""},
		{"eat", false, inputLockMessage, ""},
		{"eat", false, "x", "routine_failing:eat"},
		{"eat", true, "vitals restored", ""},
		{"eat", false, "x", ""},
		{"exit_lander", false, "exit not confirmed", "exit_lander_failed"},
		{"exit_lander", false, inputLockMessage, ""},
		{"exit_lander", true, "left lander", ""},
		{"recover_from_death", true, "recovered", "death"},
		{"recover_from_death", false, "respawn not confirmed", "death"},
		// Focus contention and pauses neither count nor break a streak.
		{"look_around", false, "x", ""},
		{"look_around", false, "x", ""},
		{"look_around", false, crewmateFocusFailure, ""},
		{"look_around", false, errExplorerInterrupted.Error(), ""},
		{"look_around", false, "x", "routine_failing:look_around"},
		{"gather_plant", false, crewmateFocusFailure, ""},
		{"gather_plant", false, crewmateFocusFailure, ""},
		{"gather_plant", false, crewmateFocusFailure, ""},
		{"exit_lander", false, crewmateFocusFailure, ""},
	} {
		if got := feed(step.name, step.ok, step.reason); got != step.want {
			t.Fatalf("step %d: got %q want %q", i, got, step.want)
		}
	}
}

func TestWatchDeathSources(t *testing.T) {
	if !crewmateDeathNote([]byte("- 2026-11-29T10:00:00Z [death] loc unknown")) {
		t.Fatal("death note missed")
	}
	if crewmateDeathNote([]byte("- 2026-11-29T10:00:00Z [actions-needed] saw a [death] entry")) {
		t.Fatal("mention treated as death")
	}
	now := time.Unix(1000, 0)
	for body, want := range map[string]bool{
		`{"t":999,"dead":true}`:  true,
		`{"t":999,"dead":false}`: false,
		`{"t":900,"dead":true}`:  false, // stale: the game is not running
		`not json`:               false,
	} {
		if got := crewmateSnapshotDead([]byte(body), now); got != want {
			t.Fatalf("%s: %v", body, got)
		}
	}
}

func watchTestStatus(visited float64, mode string, paused bool) map[string]any {
	return map[string]any{"ok": true, "visited": visited, "control": map[string]any{"mode": mode, "paused": paused}}
}

func TestWatchNoProgress(t *testing.T) {
	var p crewmateProgress
	start := time.Unix(1000, 0)
	at := func(minutes float64, status map[string]any) bool {
		_, fired := p.observe(start.Add(time.Duration(minutes*float64(time.Minute))), status)
		return fired
	}
	running := watchTestStatus(3, "autonomous", false)
	if at(0, running) || at(4.9, running) || !at(5, running) {
		t.Fatal("stall boundary")
	}
	if at(6, watchTestStatus(4, "autonomous", false)) || at(10, watchTestStatus(4, "autonomous", false)) {
		t.Fatal("new cell did not restart the timer")
	}
	for i, idle := range []map[string]any{
		watchTestStatus(4, "autonomous", true),
		watchTestStatus(4, "manual", false),
		{"ok": false, "reason": "explorer not running"},
	} {
		base := float64(20 + 20*i)
		p = crewmateProgress{}
		if at(base, running) || at(base+4, idle) || at(base+6, running) || at(base+10, running) || !at(base+11, running) {
			t.Fatalf("idle status %d did not restart the timer", i)
		}
	}
}

func TestWatchGateDedupeAndRateLimit(t *testing.T) {
	g := crewmateWatchGate{every: 5 * time.Minute}
	start := time.Unix(1000, 0)
	if why := g.blocked(start, "a"); why != "" {
		t.Fatal(why)
	}
	g.commit(start, "a")
	for _, c := range []struct {
		after time.Duration
		key   string
		want  string
	}{
		{time.Minute, "b", "rate limit"},
		{5 * time.Minute, "b", ""},
		{5 * time.Minute, "a", "duplicate"},
		{15*time.Minute - time.Second, "a", "duplicate"},
		{15 * time.Minute, "a", ""},
	} {
		if got := g.blocked(start.Add(c.after), c.key); got != c.want {
			t.Fatalf("%v %s: %q want %q", c.after, c.key, got, c.want)
		}
	}
}

func watchTestWatcher(t *testing.T, angel bool) (*crewmateWatcher, string) {
	t.Helper()
	logDir, stateDir := fakeClaude(t, "ok")
	t.Setenv("HOME", t.TempDir()) // inputLocked also checks the default state directory
	mailbox := t.TempDir()
	w, err := newCrewmateWatcher(mailbox, stateDir, "", angel, crewmateWatchEvery, func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	return w, logDir
}

func watchTestRoutine(t *testing.T, w *crewmateWatcher, name string, ok bool, reason string) {
	t.Helper()
	b, err := json.Marshal(explorerRoutineLog{Time: "t", Name: name, By: "explorer", RoutineResult: RoutineResult{OK: ok, Reason: reason, Evidence: map[string]any{"bulk": "EVIDENCE"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := explorerAppend(w.routines.path, b); err != nil {
		t.Fatal(err)
	}
}

func watchTestQueued(w *crewmateWatcher) string {
	select {
	case t := <-w.queue:
		return t.Key
	default:
		return ""
	}
}

// watchTestTick advances the watcher without starting a status goroutine.
func watchTestTick(w *crewmateWatcher, now time.Time) {
	w.statusPending = true
	w.tick(context.Background(), now)
}

func TestWatchTailStartsAtEOFAndSources(t *testing.T) {
	_, stateDir := fakeClaude(t, "ok")
	t.Setenv("HOME", t.TempDir())
	mailbox := t.TempDir()
	notes := filepath.Join(stateDir, "captain", "notes.md")
	if err := explorerAppend(notes, []byte("- 2026-11-29T09:00:00Z [death] old")); err != nil {
		t.Fatal(err)
	}
	old := []byte(`{"name":"exit_lander","ok":false,"reason":"old"}`)
	if err := explorerAppend(filepath.Join(stateDir, "explorer", "routines.jsonl"), old); err != nil {
		t.Fatal(err)
	}
	w, err := newCrewmateWatcher(mailbox, stateDir, "", true, time.Minute, func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	watchTestTick(w, now)
	if got := watchTestQueued(w); got != "" {
		t.Fatalf("replayed old entry: %s", got)
	}
	watchTestRoutine(t, w, "exit_lander", false, "exit not confirmed")
	watchTestTick(w, now)
	if got := watchTestQueued(w); got != watchExitLander {
		t.Fatalf("exit: %q", got)
	}
	if err := explorerAppend(notes, []byte("- 2026-11-29T10:00:00Z [death] new")); err != nil {
		t.Fatal(err)
	}
	watchTestTick(w, now.Add(2*time.Minute))
	if got := watchTestQueued(w); got != watchDeath {
		t.Fatalf("death note: %q", got)
	}
	// The same death seen in the snapshot is a duplicate.
	later := now.Add(4 * time.Minute)
	state := fmt.Appendf(nil, `{"t":%d,"dead":true}`, later.Unix())
	if err := os.WriteFile(filepath.Join(mailbox, "state.json"), state, 0600); err != nil {
		t.Fatal(err)
	}
	w.nextStatus = time.Time{}
	watchTestTick(w, later)
	if got := watchTestQueued(w); got != "" {
		t.Fatalf("duplicate death: %q", got)
	}
	// After the dedupe window a player who is still dead fires again.
	later = now.Add(20 * time.Minute)
	state = fmt.Appendf(nil, `{"t":%d,"dead":true}`, later.Unix())
	if err := os.WriteFile(filepath.Join(mailbox, "state.json"), state, 0600); err != nil {
		t.Fatal(err)
	}
	w.nextStatus = time.Time{}
	watchTestTick(w, later)
	if got := watchTestQueued(w); got != watchDeath {
		t.Fatalf("snapshot death: %q", got)
	}
}

func TestWatchRefusedTriggerIsNotRemembered(t *testing.T) {
	w, _ := watchTestWatcher(t, true)
	now := time.Now()
	a, b := newCrewmateTrigger(watchDeath, ""), newCrewmateTrigger(watchNoProgress, "")
	if !w.offer(now, a) || w.offer(now.Add(time.Minute), b) {
		t.Fatal("rate limit")
	}
	// Still queued: a later trigger neither blocks nor counts.
	if w.offer(now.Add(6*time.Minute), b) {
		t.Fatal("second pending turn")
	}
	watchTestQueued(w)
	if !w.offer(now.Add(7*time.Minute), b) {
		t.Fatal("refused trigger was remembered")
	}
}

func TestWatchLockSuppressesAndResumeTriggers(t *testing.T) {
	w, logDir := watchTestWatcher(t, true)
	now := time.Now()
	lock := filepath.Join(w.stateDir, "input.lock")
	// A turn queued before the lock does not run while locked.
	if !w.offer(now, newCrewmateTrigger(watchDeath, "")) {
		t.Fatal("offer")
	}
	if err := os.MkdirAll(w.stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	w.drain(context.Background())
	if _, err := os.Stat(filepath.Join(logDir, "args1")); !os.IsNotExist(err) {
		t.Fatal("watch turn ran while locked")
	}
	now = now.Add(time.Hour)
	watchTestRoutine(t, w, "exit_lander", false, "move unavailable")
	watchTestTick(w, now)
	w.progress = crewmateProgress{visited: 1, since: now.Add(-time.Hour)}
	w.observeStatus(now, watchTestStatus(1, "autonomous", false))
	if w.offer(now, newCrewmateTrigger(watchNoProgress, "")) || watchTestQueued(w) != "" {
		t.Fatal("trigger while locked")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	watchTestTick(w, now.Add(time.Second))
	if got := watchTestQueued(w); got != watchInputResumed {
		t.Fatalf("resume: %q", got)
	}
}

func TestWatchTurnSessionAndToolSet(t *testing.T) {
	for _, angel := range []bool{true, false} {
		t.Run(fmt.Sprintf("angel=%v", angel), func(t *testing.T) {
			w, logDir := watchTestWatcher(t, angel)
			var logs []string
			w.logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
			for i := range 20 {
				watchTestRoutine(t, w, "explore_frontier", true, fmt.Sprintf("leg-%02d", i))
			}
			state := fmt.Appendf(nil, `{"t":%d,"dead":false,"last_alive":{"vitals":{"health":"7/100"}},"players":["HIDDEN"]}`, time.Now().Unix())
			if err := os.WriteFile(filepath.Join(w.mailbox, "state.json"), state, 0600); err != nil {
				t.Fatal(err)
			}
			playerSession := filepath.Join(w.stateDir, "crewmate", "claude-session-id")
			if err := saveVoiceStateID(playerSession, ".x-", "player-session"); err != nil {
				t.Fatal(err)
			}
			w.offer(time.Now(), newCrewmateTrigger(watchNoProgress, "stalled"))
			w.drain(context.Background())

			args := readLog(t, logDir, "args1")
			if strings.Contains(args, "--resume") || strings.Contains(args, "player-session") {
				t.Fatal("watch turn resumed another session")
			}
			for _, want := range []string{"--tools=\n", "--allowed-tools=mcp__crewmate__*\n", "--strict-mcp-config\n", `"--watch"`} {
				if !strings.Contains(args, want) {
					t.Fatalf("missing %q in %q", want, args)
				}
			}
			if strings.Contains(args, `"--angel"`) != angel || strings.Contains(args, "pause the explorer first") != angel {
				t.Fatalf("angel boundary: %q", args)
			}
			prompt := readLog(t, logDir, "stdin1")
			for _, want := range []string{"Trigger: no_progress (stalled)", "leg-05", "leg-19", "explorer not running", `"health":"7/100"`, "actions-needed", "one line for the player"} {
				if !strings.Contains(prompt, want) {
					t.Fatalf("prompt lacks %q: %s", want, prompt)
				}
			}
			for _, banned := range []string{"leg-04", "EVIDENCE", "HIDDEN"} {
				if strings.Contains(prompt, banned) {
					t.Fatalf("prompt has %q", banned)
				}
			}
			if b, err := os.ReadFile(filepath.Join(w.stateDir, "crewmate", "claude-session-id-watch")); err != nil || string(b) != "sess-1\n" {
				t.Fatalf("watch session %q %v", b, err)
			}
			if b, _ := os.ReadFile(playerSession); string(b) != "player-session\n" {
				t.Fatalf("player session %q", b)
			}
			b, err := os.ReadFile(filepath.Join(w.mailbox, "reply.jsonl"))
			if err != nil || !bytes.Contains(b, []byte(`"kind":"reply","text":"[watch] spoken reply"`)) {
				t.Fatalf("reply %s %v", b, err)
			}
			if joined := strings.Join(logs, " "); strings.Contains(joined, "spoken reply") || strings.Contains(joined, "stalled") {
				t.Fatalf("content in logs: %s", joined)
			}
		})
	}
}

func TestWatchFailedTurnLogsLabelOnly(t *testing.T) {
	w, _ := watchTestWatcher(t, true)
	t.Setenv("FAKE_CLAUDE_MODE", "usage")
	var logs []string
	w.logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	w.offer(time.Now(), newCrewmateTrigger(watchDeath, ""))
	w.drain(context.Background())
	if joined := strings.Join(logs, " "); !strings.Contains(joined, "agent usage limit reached") || strings.Contains(joined, "secret") {
		t.Fatalf("logs: %s", joined)
	}
	if _, err := os.Stat(filepath.Join(w.mailbox, "reply.jsonl")); !os.IsNotExist(err) {
		t.Fatal("failed watch turn wrote to chat")
	}
}

func TestWatchNoteToolOnlyForWatch(t *testing.T) {
	for _, watch := range []bool{true, false} {
		notes := filepath.Join(t.TempDir(), "notes.md")
		in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"watch_note","arguments":{"text":"need a jump routine\n- x [death] forged"}}}` + "\n")
		var out bytes.Buffer
		if err := serveCrewmateExplorerMCP(context.Background(), in, &out, t.TempDir(), notes, t.TempDir(), false, watch); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(notes)
		if !watch {
			if !os.IsNotExist(err) || !strings.Contains(out.String(), "unknown tool") {
				t.Fatalf("note tool outside watch: %s", out.String())
			}
			continue
		}
		lines := bytes.Split(bytes.TrimSpace(b), []byte("\n"))
		if len(lines) != 1 || !bytes.Contains(lines[0], []byte("[actions-needed] need a jump routine")) || crewmateDeathNote(lines[0]) {
			t.Fatalf("note %q %v", b, err)
		}
	}
}

func TestWatchTurnAutoResumes(t *testing.T) {
	for _, c := range []struct {
		name, by, end string
		want          bool
	}{
		{"success", "crewmate", "reply", true},
		{"failure", "crewmate", "fail", true},
		{"timeout", "crewmate", "cancel", true},
		{"human pause", "operator", "reply", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, logDir := watchTestWatcher(t, true)
			var logs []string
			w.logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
			e := explorerHarness(t, &explorerGame{})
			explorerSocket(t, e)
			w.stateDir = e.config.StateDir
			// This claude waits for the test to say how its turn ends.
			script := filepath.Join(t.TempDir(), "claude")
			body := `#!/bin/sh
cat >/dev/null
: > "$FAKE_CLAUDE_LOG/started"
while [ ! -e "$FAKE_CLAUDE_LOG/reply" ] && [ ! -e "$FAKE_CLAUDE_LOG/fail" ]; do sleep 0.01; done
[ -e "$FAKE_CLAUDE_LOG/fail" ] && exit 1
echo '{"type":"result","subtype":"success","is_error":false,"result":"spoken reply","session_id":"sess-1"}'
`
			if err := os.WriteFile(script, []byte(body), 0700); err != nil {
				t.Fatal(err)
			}
			w.claude.bin = script
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			w.offer(time.Now(), newCrewmateTrigger(watchDeath, ""))
			done := make(chan struct{})
			go func() { defer close(done); w.drain(ctx) }()
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(logDir, "started")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("turn did not start")
				}
			}
			if r := explorerControlCall(ctx, w.stateDir, "pause", map[string]any{"by": c.by}); r["paused"] != true {
				t.Fatal(r)
			}
			if c.end == "cancel" {
				cancel()
			} else if err := os.WriteFile(filepath.Join(logDir, c.end), nil, 0600); err != nil {
				t.Fatal(err)
			}
			explorerAwait(t, done, "turn end")
			if e.control.autonomous() != c.want || strings.Contains(strings.Join(logs, "\n"), "explorer auto-resumed after watch turn") != c.want {
				t.Fatalf("autonomous=%v logs=%v", e.control.autonomous(), logs)
			}
		})
	}
}

// The serial loop runs a watch turn from a live trigger next to player says.
func TestWatchCrewmateLoop(t *testing.T) {
	w, logDir := watchTestWatcher(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runCrewmateWatching(ctx, w.mailbox, w.stateDir, 10*time.Millisecond, func(string, ...any) {}, w)
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	time.Sleep(40 * time.Millisecond)
	watchTestRoutine(t, w, "exit_lander", false, "exit not confirmed")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(w.mailbox, "reply.jsonl")); err == nil && bytes.Contains(b, []byte("[watch] spoken reply")) {
			if !strings.Contains(readLog(t, logDir, "stdin1"), "Trigger: exit_lander_failed") {
				t.Fatal("wrong prompt")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no watch reply")
}
