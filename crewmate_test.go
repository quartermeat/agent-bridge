package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCrewmateTailStartPartialAndShrink(t *testing.T) {
	path := filepath.Join(t.TempDir(), "say.jsonl")
	if err := os.WriteFile(path, []byte("old\n"), 0600); err != nil {
		t.Fatal(err)
	}
	tail := &jsonlTail{path: path}
	if got, err := tail.poll(); err != nil || len(got) != 0 {
		t.Fatalf("startup: %q %v", got, err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("part")
	_ = f.Close()
	if got, err := tail.poll(); err != nil || len(got) != 0 {
		t.Fatalf("partial: %q %v", got, err)
	}
	f, _ = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	_, _ = f.WriteString("ial\nnext\n")
	_ = f.Close()
	if got, err := tail.poll(); err != nil || len(got) != 2 || string(got[0]) != "partial" || string(got[1]) != "next" {
		t.Fatalf("complete: %q %v", got, err)
	}
	if err := os.WriteFile(path, []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := tail.poll(); err != nil || len(got) != 1 || string(got[0]) != "new" {
		t.Fatalf("shrink: %q %v", got, err)
	}
}

func TestCrewmateRequiresLiveCaptain(t *testing.T) {
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	if err := crewmateEntry(nil); err == nil || !strings.Contains(err.Error(), "only a running Captain") {
		t.Fatalf("missing parent: %v", err)
	}
	for _, tc := range []struct{ role, status, start string }{
		{"epm", "running", processStart(os.Getpid())},
		{"captain", "completed", processStart(os.Getpid())},
		{"captain", "running", "stale-start"},
	} {
		j := Job{ID: "parent", Agent: "claude", Role: tc.role, Status: tc.status, WorkerPID: os.Getpid(), WorkerStart: tc.start}
		dir, _ := jobDir(j.ID)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeJob(j); err != nil {
			t.Fatal(err)
		}
		if err := crewmateEntry([]string{"--parent-job", j.ID}); err == nil || !strings.Contains(err.Error(), "only a running Captain") {
			t.Fatalf("%s/%s/%s: %v", tc.role, tc.status, tc.start, err)
		}
	}
	parent := Job{ID: "parent", Agent: "claude", Role: "captain", Status: "running", WorkerPID: os.Getpid(), WorkerStart: processStart(os.Getpid())}
	if err := writeJob(parent); err != nil {
		t.Fatal(err)
	}
	oldCwd, _ := os.Getwd()
	defer os.Chdir(oldCwd)
	err := crewmateEntry([]string{"--parent-job", parent.ID, "--invalid"})
	if err == nil || !strings.Contains(err.Error(), "flag provided but not defined") {
		t.Fatalf("live parent did not reach command: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(state, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("jobs: %v", entries)
	}
	for _, entry := range entries {
		if entry.Name() == "parent" {
			continue
		}
		j, err := readJob(entry.Name())
		if err != nil || j.Role != "crewmate" || j.Profile != "claude-deep" || j.SpawnedBy == nil || j.SpawnedBy.AgentID != parent.ID || j.Status != "failed" {
			t.Fatalf("crewmate job: %+v %v", j, err)
		}
	}
}

func TestCrewmateSayFlowAndClaudePolicy(t *testing.T) {
	logDir, stateDir := fakeClaude(t, "ok")
	mailbox := t.TempDir()
	claude, err := newCrewmateClaude(mailbox, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	logf := func(format string, args ...any) { logs = append(logs, format) }
	if err := handleCrewmateSay(context.Background(), mailbox, claude, crewmateSay{V: 1, ID: "s-1-1", Text: "where am I?"}, logf); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(mailbox, "reply.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(b), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("reply lines: %s", b)
	}
	for i, want := range []string{"status", "reply"} {
		var row struct {
			V    int    `json:"v"`
			ID   string `json:"id"`
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(lines[i], &row); err != nil || row.V != 1 || row.ID != "s-1-1" || row.Kind != want {
			t.Fatalf("line %d: %+v %v", i, row, err)
		}
	}
	args := readLog(t, logDir, "args1")
	profiles, err := loadProfiles()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(args, "--model\n"+profiles["claude-deep"].Model+"\n") {
		t.Fatalf("crewmate model is not claude-deep: %q", args)
	}
	if got := strings.TrimSpace(readLog(t, logDir, "cwd1")); got != filepath.Join(stateDir, "crewmate") {
		t.Fatalf("runner cwd %q", got)
	}
	for _, want := range []string{"--tools=\n", "--allowed-tools=mcp__crewmate__*\n", "--strict-mcp-config\n", "--permission-mode\ndontAsk\n"} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %q in %q", want, args)
		}
	}
	for _, forbidden := range []string{"Read,", "Bash", "Edit", "WebFetch", "where am I?"} {
		if strings.Contains(args, forbidden) {
			t.Fatalf("forbidden %q in args", forbidden)
		}
	}
	if got := readLog(t, logDir, "stdin1"); got != "where am I?" {
		t.Fatalf("stdin %q", got)
	}
	if b, err := os.ReadFile(filepath.Join(stateDir, "crewmate", "claude-session-id")); err != nil || string(b) != "sess-1\n" {
		t.Fatalf("session %q %v", b, err)
	}
	if strings.Contains(strings.Join(logs, " "), "where am I?") || strings.Contains(strings.Join(logs, " "), "spoken reply") {
		t.Fatal("conversation text in logs")
	}
}

func TestCrewmateDaemonStartsAtEOF(t *testing.T) {
	logDir, stateDir := fakeClaude(t, "ok")
	mailbox := t.TempDir()
	sayPath := filepath.Join(mailbox, "say.jsonl")
	if err := crewmateAppend(sayPath, map[string]any{"v": 1, "id": "s-old", "text": "old"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runCrewmate(ctx, mailbox, stateDir, 10*time.Millisecond, func(string, ...any) {}) }()
	time.Sleep(40 * time.Millisecond)
	if err := crewmateAppend(sayPath, map[string]any{"v": 1, "id": "s-new", "text": "new"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(mailbox, "reply.jsonl")); err == nil && bytes.Contains(b, []byte(`"kind":"reply"`)) {
			if bytes.Contains(b, []byte("s-old")) || !bytes.Contains(b, []byte("s-new")) {
				t.Fatalf("replayed or missed say: %s", b)
			}
			if got := readLog(t, logDir, "stdin1"); got != "new" {
				t.Fatalf("stdin %q", got)
			}
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon did not reply")
}

func TestCrewmateUsageErrorIsFixed(t *testing.T) {
	_, stateDir := fakeClaude(t, "usage")
	mailbox := t.TempDir()
	claude, err := newCrewmateClaude(mailbox, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := handleCrewmateSay(context.Background(), mailbox, claude, crewmateSay{V: 1, ID: "s-1", Text: "secret"}, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(mailbox, "reply.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`"kind":"error","text":"agent usage limit reached"`)) || bytes.Contains(b, []byte("secret")) {
		t.Fatalf("error reply: %s", b)
	}
}

func TestCrewmateCaptainSessionIsSeparate(t *testing.T) {
	logDir, stateDir := fakeClaude(t, "ok")
	mailbox := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runCrewmate(ctx, mailbox, stateDir, 10*time.Millisecond, func(string, ...any) {}) }()
	time.Sleep(40 * time.Millisecond)
	sayPath := filepath.Join(mailbox, "say.jsonl")
	if err := crewmateAppend(sayPath, map[string]any{"v": 1, "id": "s-human", "text": "hello"}); err != nil {
		t.Fatal(err)
	}
	if err := crewmateAppend(sayPath, map[string]any{"v": 1, "id": "c-test", "from": "captain", "text": "coordinates?"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile(filepath.Join(mailbox, "reply.jsonl"))
		if bytes.Count(b, []byte(`"kind":"reply"`)) == 2 {
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if got := readLog(t, logDir, "stdin1"); got != "hello" {
				t.Fatalf("human prompt %q", got)
			}
			if got := readLog(t, logDir, "stdin2"); got != "[captain asks] coordinates?" {
				t.Fatalf("captain prompt %q", got)
			}
			for _, name := range []string{"claude-session-id", "claude-session-id-captain"} {
				if _, err := os.Stat(filepath.Join(stateDir, "crewmate", name)); err != nil {
					t.Fatal(err)
				}
			}
			if strings.Contains(readLog(t, logDir, "args2"), "--resume") {
				t.Fatal("captain resumed human session")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("missing crewmate replies")
}

func TestCrewmateMCPListAndCall(t *testing.T) {
	mailbox := t.TempDir()
	responded := make(chan struct{})
	go func() {
		defer close(responded)
		path := filepath.Join(mailbox, "req.jsonl")
		for i := 0; i < 100; i++ {
			if b, err := os.ReadFile(path); err == nil {
				var req struct {
					V    int    `json:"v"`
					ID   string `json:"id"`
					Tool string `json:"tool"`
				}
				if json.Unmarshal(bytes.TrimSpace(b), &req) == nil && req.V == 1 && req.Tool == "game_state" {
					_ = crewmateAppend(filepath.Join(mailbox, "resp.jsonl"), map[string]any{"v": 1, "id": req.ID, "ok": true, "result": map[string]any{"map": "test"}})
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	in := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}\n" +
		"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"game_state\",\"arguments\":{}}}\n")
	var out bytes.Buffer
	if err := serveCrewmateMCP(context.Background(), in, &out, mailbox); err != nil {
		t.Fatal(err)
	}
	<-responded
	var list, call map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n")) {
		var msg map[string]any
		if err := json.Unmarshal(line, &msg); err != nil {
			t.Fatal(err)
		}
		switch msg["id"].(float64) {
		case 1:
			list = msg
		case 2:
			call = msg
		}
	}
	tools := list["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 12 {
		t.Fatalf("tools %d", len(tools))
	}
	for i, want := range []string{"game_state", "player_state", "inventory", "containers", "quests", "bindings", "drone_state", "nearby", "find", "inspect", "snapshot", "game_notes"} {
		if got := tools[i].(map[string]any)["name"]; got != want {
			t.Fatalf("tool %d: %v", i, got)
		}
	}
	result := call["result"].(map[string]any)
	if result["isError"] != false || !strings.Contains(result["content"].([]any)[0].(map[string]any)["text"].(string), `"map":"test"`) {
		t.Fatalf("call: %#v", result)
	}
}

func TestCrewmateSnapshotAgeAndVersion(t *testing.T) {
	mailbox := t.TempDir()
	state, _ := json.Marshal(map[string]any{"t": time.Now().Add(-2 * time.Second).Unix(), "players": []any{}})
	if err := os.WriteFile(filepath.Join(mailbox, "state.json"), state, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mailbox, "hello.json"), []byte(`{"v":1,"mod_version":"0.2.0"}`), 0600); err != nil {
		t.Fatal(err)
	}
	result := crewmateSnapshot(mailbox)
	if result["isError"] != false {
		t.Fatalf("snapshot: %#v", result)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(result["content"].([]any)[0].(map[string]string)["text"]), &body); err != nil {
		t.Fatal(err)
	}
	if body["mod_version"] != "0.2.0" || body["age_s"].(float64) < 1 {
		t.Fatalf("snapshot: %#v", body)
	}
}

func TestCrewmateToolTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	result := crewmateCallGame(ctx, t.TempDir(), "inventory", json.RawMessage("{}"))
	if result["isError"] != true || result["content"].([]any)[0].(map[string]string)["text"] != "game did not respond" {
		t.Fatalf("result: %#v", result)
	}
}
