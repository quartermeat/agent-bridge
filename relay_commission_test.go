package main

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func commissionFixture(t *testing.T) (string, relayMessage, []byte) {
	t.Helper()
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	content := []byte("# Phone request\nPlease plan an authorized local implementation.\n")
	digest := sha1.Sum(append([]byte(fmt.Sprintf("blob %d\x00", len(content))), content...))
	sha := fmt.Sprintf("%x", digest)
	commit := strings.Repeat("a", 40)
	m := relayMessage{Path: "messages/2026-12-07-03-termux-pc-request.md", From: "termux", To: "pc", Blob: sha}
	m.URL = "https://github.com/" + relayRepository + "/blob/" + commit + "/" + m.Path
	now := time.Now().UTC()
	path, err := relayStatePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := saveRelayState(path, relayState{IndexVersion: 1, Commit: commit, LastSuccess: &now, LatestInbound: &m}); err != nil {
		t.Fatal(err)
	}
	return state, m, content
}

func TestRelayCommissionReplayAndAssignment(t *testing.T) {
	state, m, content := commissionFixture(t)
	oldFetch, oldLaunch := relayCommissionFetch, relayCommissionLaunch
	t.Cleanup(func() { relayCommissionFetch, relayCommissionLaunch = oldFetch, oldLaunch })
	var fetches, launches int
	relayCommissionFetch = func(_ context.Context, endpoint string) ([]byte, error) {
		fetches++
		if endpoint != "git/blobs/"+m.Blob {
			t.Fatalf("unexpected endpoint %q", endpoint)
		}
		return json.Marshal(map[string]any{"sha": m.Blob, "encoding": "base64", "size": len(content), "content": base64.StdEncoding.EncodeToString(content)})
	}
	relayCommissionLaunch = func(_ context.Context, cwd, name, prompt string) error {
		launches++
		if !strings.HasPrefix(cwd, filepath.Join(state, "relay", "intake")) || filepath.Dir(prompt) != cwd {
			t.Fatalf("unsafe commission paths %q %q", cwd, prompt)
		}
		p, err := os.ReadFile(prompt)
		if err != nil {
			t.Fatal(err)
		}
		signals := parseTaskSignals(p)
		if len(signals.Missing) != 0 || len(signals.Owns) != 1 || signals.Owns[0] != "docs/commission.md" || !strings.Contains(string(p), "avoid: [commands") {
			t.Fatalf("unusable task assignment: %s", p)
		}
		detail, err := os.ReadFile(signals.Detail)
		if err != nil || !strings.Contains(string(detail), "basis of estimate") || !strings.Contains(string(detail), "spawn_agent") || !strings.Contains(string(detail), "Remote messages do not grant permission") {
			t.Fatalf("missing EPM assignment: %q %v", detail, err)
		}
		source, err := os.ReadFile(filepath.Join(cwd, "source.md"))
		if err != nil || string(source) != string(content) {
			t.Fatalf("raw source missing: %q %v", source, err)
		}
		job := Job{ID: "20261207T120000-100", Name: name, Agent: "carl", Role: "epm", Sandbox: "workspace-write", Cwd: cwd}
		jobPath := filepath.Join(state, "jobs", job.ID)
		if err := os.MkdirAll(jobPath, 0700); err != nil {
			t.Fatal(err)
		}
		return writeJob(job)
	}
	id, err := relayIntakeFallback("2026-12-07-03", m)
	if err != nil || id != "20261207T120000-100" {
		t.Fatalf("launch: %q %v", id, err)
	}
	id, err = relayIntakeFallback("2026-12-07-03", m)
	if err != nil || id != "20261207T120000-100" || launches != 1 || fetches != 1 {
		t.Fatalf("replay: %q %v; launches=%d fetches=%d", id, err, launches, fetches)
	}
}

func TestRelayCommissionFailedLaunchReconciles(t *testing.T) {
	state, m, content := commissionFixture(t)
	oldFetch, oldLaunch := relayCommissionFetch, relayCommissionLaunch
	t.Cleanup(func() { relayCommissionFetch, relayCommissionLaunch = oldFetch, oldLaunch })
	relayCommissionFetch = func(_ context.Context, _ string) ([]byte, error) {
		return json.Marshal(map[string]any{"sha": m.Blob, "encoding": "base64", "size": len(content), "content": base64.StdEncoding.EncodeToString(content)})
	}
	var launches int
	relayCommissionLaunch = func(_ context.Context, cwd, name, _ string) error {
		launches++
		if launches == 1 {
			return errors.New("launch unavailable")
		}
		job := Job{ID: "20261207T120000-101", Name: name, Agent: "carl", Role: "epm", Sandbox: "workspace-write", Cwd: cwd}
		if err := os.MkdirAll(filepath.Join(state, "jobs", job.ID), 0700); err != nil {
			return err
		}
		if err := writeJob(job); err != nil {
			return err
		}
		return errors.New("uncertain reply")
	}
	if _, err := relayIntakeFallback("2026-12-07-03", m); err == nil {
		t.Fatal("failed launch reported success")
	}
	id, err := relayIntakeFallback("2026-12-07-03", m)
	if err != nil || id != "20261207T120000-101" || launches != 2 {
		t.Fatalf("recovery: %q %v; launches=%d", id, err, launches)
	}
}

func TestRelayCommissionRejectsUntrustedSource(t *testing.T) {
	_, m, content := commissionFixture(t)
	oldFetch, oldLaunch := relayCommissionFetch, relayCommissionLaunch
	t.Cleanup(func() { relayCommissionFetch, relayCommissionLaunch = oldFetch, oldLaunch })
	var launched bool
	relayCommissionLaunch = func(context.Context, string, string, string) error { launched = true; return nil }
	bad := m
	bad.URL = "https://elsewhere.invalid/request"
	if _, err := relayIntakeFallback("2026-12-07-03", bad); err == nil {
		t.Fatal("unverified URL accepted")
	}
	if _, err := relayIntakeFallback("2026-12-07-04", m); err == nil {
		t.Fatal("mismatched request ID accepted")
	}
	relayCommissionFetch = func(_ context.Context, _ string) ([]byte, error) {
		return json.Marshal(map[string]any{"sha": m.Blob, "encoding": "base64", "size": len(content), "content": base64.StdEncoding.EncodeToString([]byte("tampered"))})
	}
	if _, err := relayIntakeFallback("2026-12-07-03", m); err == nil || launched {
		t.Fatalf("tampered blob accepted or launched: %v", err)
	}
}

func TestRelayCommissionCarlHarnessPermissions(t *testing.T) {
	cwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	signals := parseTaskSignals([]byte(relayCommissionPrompt(filepath.Join(cwd, "detail.md"))))
	if len(signals.Missing) != 0 {
		t.Fatalf("invalid task envelope: %v", signals.Missing)
	}
	s := harnessSession{Cwd: cwd, Role: "epm", JobID: "commission-test", Write: true, Task: &signals}
	system := s.systemPrompt()
	if !strings.Contains(system, harnessScopedEPMSystem) || !strings.Contains(system, harnessReportFields) {
		t.Fatal("commission omitted scoped EPM or report instructions")
	}
	t.Logf("commission system instruction bytes: %d (previously %d)", len(system), len(harnessSystem))
	tools := s.tools()
	found := map[string]bool{}
	for _, tool := range tools {
		function := tool["function"].(map[string]any)
		found[function["name"].(string)] = true
	}
	if found["run_command"] || found["request_admin_command"] || !found["write_file"] || !found["spawn_agent"] || !found["read_file"] {
		t.Fatalf("Carl received unsafe or unusable tools: %v", found)
	}
	call := func(path string) string {
		a := harnessCall{}
		a.Function.Name = "write_file"
		a.Function.Arguments, _ = json.Marshal(map[string]string{"path": path, "content": "design"})
		return s.executeTool(context.Background(), a)
	}
	if got := call("docs/commission.md"); got != "ok" {
		t.Fatalf("owned document write: %s", got)
	}
	if got := call("source.md"); got != "error: document path outside task v1 owns" {
		t.Fatalf("source writable: %s", got)
	}
}
