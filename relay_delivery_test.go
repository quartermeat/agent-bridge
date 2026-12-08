package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRelayAvailableEPMs(t *testing.T) {
	base := AgentUsage{ID: "codex-interactive", Provider: "codex", SessionID: "user", HostPID: 234, ReportOrigin: "event", ActivityState: "ready"}
	busy, worker, watchdog := base, base, base
	busy.ID, busy.ActiveJobIDs = "busy", []string{"job1"}
	worker.ID, worker.SessionID = "worker", "job-session"
	watchdog.ID, watchdog.ReportOrigin = "watchdog", "watchdog"
	carl := AgentUsage{ID: "local-harness-example", Name: "carl", Provider: "carl", ActivityState: "ready"}
	s := Snapshot{Agents: []AgentUsage{busy, worker, watchdog, base, carl}, Jobs: []Job{{Role: "coder", SessionID: "job-session"}}}
	if got := relayAvailableEPMs(s); !reflect.DeepEqual(got, []string{base.ID, carl.ID}) {
		t.Fatal(got)
	}
}

func TestRelayOwnerBriefAndSupervisedWorker(t *testing.T) {
	state, m, _ := commissionFixture(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := filepath.Join(home, "work", "example")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", repo, "init", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	id := relayIntakeID(m)
	path, _ := relayIntakePath()
	if err := relayIntakeSave(path, relayIntakeState{Version: 1, Tickets: []relayIntakeTicket{{ID: id, State: "owner_wait", Message: m}}}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := relayOwnerBrief(id, repo, strings.NewReader("Implement the local example and test its output."), &out); err != nil {
		t.Fatal(err)
	}
	scope, err := relayLocalAssignment(id)
	if err != nil || scope.Project != repo {
		t.Fatal(scope, err)
	}
	s := harnessSession{Role: "epm", JobID: "local-test", Cwd: state, Write: true, RelayAssignment: &scope, SpoolDir: filepath.Join(state, "spool"), SpawnStatusTimeout: time.Millisecond}
	if err := os.MkdirAll(s.SpoolDir, 0700); err != nil {
		t.Fatal(err)
	}
	a := map[string]any{"role": "coder", "agent": "codex", "task": "example-work", "reason": "Implement the owner brief", "repo": repo, "goal": "Produce the example", "owns": []string{"example.go"}, "avoid": []string{"README.md"}, "checks": []string{"go test ./..."}, "complexity": "quick"}
	var c harnessCall
	c.Function.Name = "spawn_agent"
	c.Function.Arguments, _ = json.Marshal(a)
	got := s.executeTool(context.Background(), c)
	if strings.HasPrefix(got, "error:") {
		t.Fatal(got)
	}
	matches, err := filepath.Glob(filepath.Join(s.SpoolDir, "*.yaml"))
	if err != nil || len(matches) != 1 {
		t.Fatal(matches, err, got)
	}
	a["repo"] = filepath.Join(home, "work", "other")
	c.Function.Arguments, _ = json.Marshal(a)
	if got := s.executeTool(context.Background(), c); !strings.HasPrefix(got, "error:") {
		t.Fatal(got)
	}
	c.Function.Name = "read_file"
	c.Function.Arguments, _ = json.Marshal(map[string]string{"path": "/etc/passwd"})
	if got := s.executeTool(context.Background(), c); !strings.HasPrefix(got, "error:") {
		t.Fatal("read escaped fallback scope")
	}
}
