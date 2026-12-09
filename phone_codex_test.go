package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPhoneCodexCommand(t *testing.T) {
	id := "phone-coder-11111111-1111-4111-8111-111111111111"
	cwd := filepath.Join(t.TempDir(), id)
	if err := os.MkdirAll(filepath.Join(cwd, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	j := Job{ID: id, Agent: "codex", Role: "coder", Cwd: cwd, Sandbox: "workspace-write", PhoneLaunchSHA256: strings.Repeat("a", 64), SpawnedBy: &Spawner{AgentID: "phone-launch-11111111-1111-4111-8111-111111111111"}}
	t.Setenv("AGENT_BRIDGE_SECRET", "must-not-pass")
	cmd, err := phoneCodexCommand(j, "/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Dir != cwd || cmd.Path != "/bin/true" {
		t.Fatalf("wrong command root or binary: %+v", cmd)
	}
	joined := strings.Join(cmd.Args, "\n")
	for _, want := range []string{"--ignore-user-config", "--ignore-rules", "--strict-config", "--ephemeral", `default_permissions="phone-child"`, `approval_policy="never"`, `shell_environment_policy.inherit="none"`, `":root"="deny"`, `":minimal"="read"`, `"."="write"`, `network={enabled=false}`, "projects.", "trust_level=\"untrusted\"", "--disable\nhooks", "--disable\napps", "--disable\nplugins"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in command", want)
		}
	}
	for _, forbidden := range []string{"--add-dir", "--sandbox", "--dangerously-bypass-approvals-and-sandbox", "--approve-for-me"} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("forbidden argument %q", forbidden)
		}
	}
	if got := cmd.Args[len(cmd.Args)-1]; got != "-" {
		t.Fatalf("prompt must come from stdin, got %q", got)
	}
	for _, env := range cmd.Env {
		if strings.Contains(env, "AGENT_BRIDGE_SECRET") {
			t.Fatal("unrelated host variable reached child")
		}
	}
}

func TestPhoneCodexRejectsUnsafeJob(t *testing.T) {
	id := "phone-coder-11111111-1111-4111-8111-111111111111"
	cwd := filepath.Join(t.TempDir(), id)
	if err := os.MkdirAll(filepath.Join(cwd, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	base := Job{ID: id, Agent: "codex", Role: "coder", Cwd: cwd, Sandbox: "workspace-write", PhoneLaunchSHA256: strings.Repeat("a", 64), SpawnedBy: &Spawner{AgentID: "phone-launch-11111111-1111-4111-8111-111111111111"}}
	cases := map[string]func(*Job){
		"unsigned":        func(j *Job) { j.PhoneLaunchSHA256 = "" },
		"ordinary":        func(j *Job) { j.ID = "ordinary" },
		"other agent":     func(j *Job) { j.Agent = "claude" },
		"read-only":       func(j *Job) { j.Sandbox = "read-only" },
		"other directory": func(j *Job) { j.Cwd = filepath.Dir(cwd) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			j := base
			mutate(&j)
			if _, err := phoneCodexCommand(j, "/bin/true"); err == nil {
				t.Fatal("accepted unsafe job")
			}
		})
	}
	link := filepath.Join(t.TempDir(), id)
	if err := os.Symlink(cwd, link); err != nil {
		t.Fatal(err)
	}
	j := base
	j.Cwd = link
	if _, err := phoneCodexCommand(j, "/bin/true"); err == nil {
		t.Fatal("accepted symlink workspace")
	}
}
