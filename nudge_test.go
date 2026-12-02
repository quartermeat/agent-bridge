package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func nudgeFixture(t *testing.T) (*nudgeWatch, *time.Time, *[]string) {
	t.Helper()
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	calls := []string{}
	c := nudgeConfig{status: filepath.Join(dir, "source.json"), stateDir: filepath.Join(dir, "state"), to: "agent-bridge-39", claudeBin: "claude", claudeModel: "claude-haiku-5-5", idleAfter: 4 * time.Minute, repokeEvery: 20 * time.Minute, lineWorkingGrace: 10 * time.Minute, tickFrozen: 5 * time.Minute, stale: 10 * time.Minute, timeout: 3 * time.Minute, minLabs: 12, workingPhases: map[string]bool{"observing-action": true, "line-working": true}, recovery: true}
	w, err := newNudgeWatch(c, func() time.Time { return now }, func(_ context.Context, _, _, p string) error { calls = append(calls, p); return nil })
	if err != nil {
		t.Fatal(err)
	}
	return w, &now, &calls
}
func nudgeWriteSource(t *testing.T, w *nudgeWatch, now time.Time, phase, detail, tick string, age time.Duration) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"phase": phase, "detail": detail, "game_tick": json.Number(tick), "observed_at": now.Add(-age)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.c.status, b, 0600); err != nil {
		t.Fatal(err)
	}
}
func nudgeAdvance(t *testing.T, w *nudgeWatch, now *time.Time, d time.Duration, phase, detail, tick string, age time.Duration) {
	t.Helper()
	*now = now.Add(d)
	nudgeWriteSource(t, w, *now, phase, detail, tick, age)
	if err := w.cycle(); err != nil {
		t.Fatal(err)
	}
}
func nudgeHasReason(s nudgeStatus, part string) bool {
	for _, r := range s.Reasons {
		if strings.Contains(r, part) {
			return true
		}
	}
	return false
}

func TestNudgeClaudeArguments(t *testing.T) {
	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args")
	bin := filepath.Join(dir, "claude")
	script := "#!/bin/sh\nprintf '%s\\0' \"$@\" > " + strconv.Quote(argsPath) + "\nprintf '{\"is_error\":false,\"result\":\"ok\"}\\n'\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	prompt := "Send ONE message:\nhello"
	if err := nudgeExec(context.Background(), bin, "claude-haiku-5-5", prompt); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
	want := []string{"-p", "--output-format", "json", "--model", "claude-haiku-5-5", "--allowedTools", "SendMessage,ListAgents", "--", prompt}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("claude args = %#v, want %#v", got, want)
	}
}

func TestNudgeIdleThresholdRepokeAndRecovery(t *testing.T) {
	w, now, calls := nudgeFixture(t)
	nudgeAdvance(t, w, now, 0, "cooldown", "waiting", "1", 0)
	if !w.s.Idle || len(*calls) != 0 {
		t.Fatalf("initial: %+v, calls %d", w.s, len(*calls))
	}
	nudgeAdvance(t, w, now, 3*time.Minute, "cooldown", "waiting", "2", 0)
	if len(*calls) != 0 {
		t.Fatal("early poke")
	}
	nudgeAdvance(t, w, now, time.Minute, "cooldown", "waiting", "3", 0)
	if len(*calls) != 1 || !strings.Contains((*calls)[0], "Factorio crew idle 4 min: cooldown") || !strings.Contains((*calls)[0], "Get the crew working again.") {
		t.Fatalf("poke: %v", *calls)
	}
	nudgeAdvance(t, w, now, 19*time.Minute, "cooldown", "waiting", "4", 0)
	if len(*calls) != 1 {
		t.Fatal("repoked early")
	}
	nudgeAdvance(t, w, now, time.Minute, "cooldown", "waiting", "5", 0)
	if len(*calls) != 2 {
		t.Fatal("no repoke")
	}
	nudgeAdvance(t, w, now, time.Minute, "observing-action", "running", "6", 0)
	if w.s.Idle || len(*calls) != 3 || !strings.Contains((*calls)[2], "crew working again") {
		t.Fatalf("recovery: %+v %v", w.s, *calls)
	}
	nudgeAdvance(t, w, now, time.Minute, "observing-action", "running", "7", 0)
	if len(*calls) != 3 {
		t.Fatal("duplicate recovery")
	}
	b, err := os.ReadFile(filepath.Join(w.c.stateDir, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved nudgeStatus
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Idle || saved.IdleSince != nil || saved.PokesToday != 2 || saved.LastPokeAt == nil || !saved.LastPokeOK {
		t.Fatalf("saved: %+v", saved)
	}
	b, err = os.ReadFile(filepath.Join(w.c.stateDir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), "\n") != 3 {
		t.Fatalf("events: %s", b)
	}
}
func TestNudgeFrozenStaleAndLabRule(t *testing.T) {
	w, now, _ := nudgeFixture(t)
	nudgeAdvance(t, w, now, 0, "observing-action", "running", "10", 0)
	if w.s.Idle {
		t.Fatal("working marked idle")
	}
	nudgeAdvance(t, w, now, 5*time.Minute, "observing-action", "running", "10", 0)
	if !nudgeHasReason(w.s, "game tick frozen") {
		t.Fatalf("reasons: %v", w.s.Reasons)
	}
	nudgeAdvance(t, w, now, time.Minute, "observing-action", "running", "11", 11*time.Minute)
	if !nudgeHasReason(w.s, "status stale") || nudgeHasReason(w.s, "game tick frozen") {
		t.Fatalf("reasons: %v", w.s.Reasons)
	}
	nudgeAdvance(t, w, now, time.Minute, "line-working", "8 labs active", "12", 0)
	if w.s.Idle {
		t.Fatal("lab grace missing")
	}
	nudgeAdvance(t, w, now, 10*time.Minute, "line-working", "labs 8 active", "13", 0)
	if !nudgeHasReason(w.s, "line has 8 labs") {
		t.Fatalf("reasons: %v", w.s.Reasons)
	}
	nudgeAdvance(t, w, now, time.Minute, "line-working", "12 labs active", "14", 0)
	if w.s.Idle || w.s.LowLabsSince != nil {
		t.Fatal("lab recovery missing")
	}
	nudgeAdvance(t, w, now, time.Minute, "blocked-owner", "waiting", "15", 0)
	if !nudgeHasReason(w.s, "phase not working") {
		t.Fatal("phase rule missing")
	}
}
func TestNudgeRestartAndDryRun(t *testing.T) {
	w, now, calls := nudgeFixture(t)
	w.c.dryRun = true
	nudgeAdvance(t, w, now, 0, "holding", "waiting", "1", 0)
	nudgeAdvance(t, w, now, 4*time.Minute, "holding", "waiting", "2", 0)
	if len(*calls) != 0 || w.s.PokesToday != 0 || w.s.LastPokeAt == nil {
		t.Fatalf("dry run: %+v %v", w.s, *calls)
	}
	w2, err := newNudgeWatch(w.c, func() time.Time { return *now }, func(_ context.Context, _, _, p string) error { *calls = append(*calls, p); return nil })
	if err != nil {
		t.Fatal(err)
	}
	nudgeAdvance(t, w2, now, time.Minute, "holding", "waiting", "3", 0)
	if w2.s.LastPokeAt == nil || !w2.s.LastPokeAt.Equal(now.Add(-time.Minute)) {
		t.Fatal("restart lost poke spacing")
	}
	nudgeAdvance(t, w2, now, time.Minute, "observing-action", "running", "4", 0)
	b, err := os.ReadFile(filepath.Join(w.c.stateDir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "dry-run-poke") || !strings.Contains(string(b), "dry-run-recovery") || len(*calls) != 0 {
		t.Fatalf("dry run events: %s calls %d", b, len(*calls))
	}
}
func TestNudgeUnavailableStatus(t *testing.T) {
	w, now, _ := nudgeFixture(t)
	if err := w.cycle(); err != nil {
		t.Fatal(err)
	}
	if !w.s.Idle || w.s.Phase != "unavailable" || w.s.LastError == "" {
		t.Fatalf("missing source: %+v", w.s)
	}
	nudgeAdvance(t, w, now, time.Minute, "observing-action", "running", "1", 0)
	if w.s.Idle || w.s.LastError != "" {
		t.Fatalf("recovery: %+v", w.s)
	}
}

func TestNudgePilotSource(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "actions.jsonl")
	data := `{"t": "2026-12-01T21:49:55-0500", "args": ["call", "status"]}` + "\n" +
		`{"t": "2026-12-01T21:50:03-0500", "args": ["call", "run_plan", "{}"]}` + "\n"
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := nudgePilotSource(p, "factorio-pilot", func(string) string { return "active" })
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 2, 2, 50, 3, 0, time.UTC)
	if !src.ObservedAt.Equal(want) || src.Phase != "pilot-active" || !strings.Contains(src.Detail, "run_plan") {
		t.Fatalf("source = %+v", src)
	}
	src, _ = nudgePilotSource(p, "factorio-pilot", func(string) string { return "inactive" })
	if src.Phase != "pilot-unit-inactive" {
		t.Fatalf("phase = %q", src.Phase)
	}
}

func TestNudgePilotModeIdleWhenStale(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "actions.jsonl")
	if err := os.WriteFile(p, []byte(`{"t": "2026-12-01T21:50:03-0500", "args": ["call", "status"]}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 2, 3, 5, 0, 0, time.UTC)
	c := nudgeConfig{stateDir: dir, pilotActions: p, pilotUnit: "u", unitState: func(string) string { return "active" },
		workingPhases: map[string]bool{"pilot-active": true}, stale: 10 * time.Minute, tickFrozen: 5 * time.Minute,
		idleAfter: 0, repokeEvery: time.Hour, to: "x", dryRun: true}
	w, err := newNudgeWatch(c, func() time.Time { return now }, func(context.Context, string, string, string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := w.cycle(); err != nil {
		t.Fatal(err)
	}
	if !w.s.Idle || len(w.s.Reasons) != 1 || w.s.Reasons[0] != "status stale" {
		t.Fatalf("status = %+v", w.s)
	}
}
