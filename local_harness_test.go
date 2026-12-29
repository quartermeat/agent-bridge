package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

func TestReadOnlyBridgeRequest(t *testing.T) {
	s := harnessSession{JobID: "fixture", Role: "epm"}
	s.ensureHistory("What project am I working on?")
	system := s.Messages[0].Content
	if !strings.Contains(system, harnessReadOnlyEPMSystem) || strings.Contains(system, "run_command") || strings.Contains(system, "Interactive supervision") {
		t.Fatal("unexpected read-only job instructions")
	}
	names := map[string]bool{}
	for _, tool := range s.tools() {
		names[tool["function"].(map[string]any)["name"].(string)] = true
	}
	for _, name := range []string{"read_file", "list_files", "search", "spawn_agent", "wait_job"} {
		if !names[name] {
			t.Errorf("missing %s", name)
		}
	}
	for _, name := range []string{"write_file", "edit_file", "run_command", "request_admin_command", "start_timer"} {
		if names[name] {
			t.Errorf("unavailable tool advertised: %s", name)
		}
	}
	s.Task = &taskSignals{}
	if !strings.Contains(s.systemPrompt(), "report: v2") {
		t.Fatal("missing structured report instructions")
	}
	s.Write = true
	if s.systemPrompt() != harnessSystem {
		t.Fatal("unexpected writable EPM prompt")
	}
}

func TestValidateHarnessModel(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var data struct{ Model string }
		if r.URL.Path != "/api/show" || r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&data) != nil {
			t.Error("unexpected model lookup")
			w.WriteHeader(400)
			return
		}
		if data.Model != "alias" {
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	fakeOllama(t, server.Client().Transport.RoundTrip)
	models := []string{"gemma4:26b"}
	for _, name := range []string{models[0], "alias"} {
		if err := validateHarnessModel(context.Background(), server.URL, name, models); err != nil {
			t.Fatal(err)
		}
	}
	err := validateHarnessModel(context.Background(), server.URL, "gemma4:20b", models)
	if calls != 2 || !errors.Is(err, errHarnessModelMissing) || !strings.Contains(err.Error(), models[0]) {
		t.Fatalf("lookups=%d, error=%v", calls, err)
	}
}

func TestHarnessStartupModelPreference(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	models := []string{"first", "loaded", "saved"}
	loaded := map[string]bool{"loaded": true}
	check := func(explicit, promptFile, want string) {
		t.Helper()
		got, err := harnessStartupModel(explicit, promptFile, models, loaded)
		if err != nil || got != want {
			t.Fatalf("startup model: got %q, %v; want %q", got, err, want)
		}
	}
	check("", "", "loaded")
	path := filepath.Join(config, "carl", "model")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("saved\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check("", "", "saved")
	check("explicit", "", "explicit")
	check("", "prompt.txt", "loaded")
	if err := os.WriteFile(path, []byte("two names\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := harnessStartupModel("", "", models, loaded); err == nil {
		t.Fatal("expected invalid preference error")
	}
	check("explicit", "", "explicit")
	check("", "prompt.txt", "loaded")
}

func harnessTestCall(s *harnessSession, ctx context.Context, name string, args map[string]string) string {
	b, _ := json.Marshal(args)
	c := harnessCall{}
	c.Function.Name, c.Function.Arguments = name, b
	return s.executeTool(ctx, c)
}

func testSpawnCall(s *harnessSession, args map[string]any) string {
	b, _ := json.Marshal(args)
	c := harnessCall{}
	c.Function.Name, c.Function.Arguments = "spawn_agent", b
	return s.executeTool(context.Background(), c)
}

func TestHarnessSpawnStructuredRequest(t *testing.T) {
	state, spool, home := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	cwd := filepath.Join(home, "work", "snake")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", cwd).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	s := harnessSession{Cwd: cwd, Role: "epm", JobID: "parent-job", SpoolDir: spool, SpawnStatusTimeout: time.Millisecond}
	detail := filepath.Join(cwd, "detail.md")
	if err := os.WriteFile(detail, []byte("Role: coding worker\n"), 0600); err != nil {
		t.Fatal(err)
	}
	base := map[string]any{"role": "coder", "agent": "codex", "repo": cwd, "task": "build-snake", "reason": "Build Snake"}
	t.Run("Carl agent", func(t *testing.T) {
		for _, agent := range []string{"carl", "ollama"} {
			args := map[string]any{"role": "coder", "agent": agent, "repo": cwd, "task": "carl-worker", "reason": "Test", "goal": "Build Snake", "owns": []string{"main.go"}, "checks": []string{"go test ./..."}}
			got := testSpawnCall(&s, args)
			if !strings.Contains(got, "still queued") {
				t.Fatal(got)
			}
			id := strings.Fields(got)[1]
			rec, err := readRecord(spool, id)
			if err != nil || rec.Request.Agent != "carl" {
				t.Fatalf("%s: %+v %v", agent, rec.Request, err)
			}
		}
	})
	t.Run("inline and relative paths", func(t *testing.T) {
		args := map[string]any{}
		for k, v := range base {
			args[k] = v
		}
		args["repo"] = "."
		args["goal"] = "Build Snake"
		args["owns"] = []string{"main.go"}
		args["avoid"] = []string{"profiles.go"}
		args["checks"] = []string{"go test ./..."}
		args["complexity"] = "std"
		args["detail"] = "detail.md"
		got := testSpawnCall(&s, args)
		if !strings.Contains(got, "still queued") || strings.Contains(got, "approve ") {
			t.Fatal(got)
		}
		id := strings.Fields(got)[1]
		rec, err := readRecord(spool, id)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Request.Repo != cwd || rec.Request.PromptFile != filepath.Join(state, "spawn-requests", id, "task.yaml") {
			t.Fatal(rec.Request)
		}
		prompt, err := os.ReadFile(rec.Request.PromptFile)
		if err != nil {
			t.Fatal(err)
		}
		generated := filepath.Join(state, "spawn-requests", id, "detail.md")
		b, err := os.ReadFile(generated)
		if err != nil || !strings.Contains(string(b), "Role: coding worker") || !strings.Contains(string(b), "report: v2") || !strings.Contains(string(b), "go test ./...") {
			t.Fatal(err, string(b))
		}
		if !strings.Contains(string(prompt), generated) || !strings.Contains(string(prompt), "go test ./...") {
			t.Fatal(string(prompt))
		}
	})
	t.Run("invented detail path is ignored", func(t *testing.T) {
		args := map[string]any{"role": "coder", "agent": "codex", "repo": cwd, "task": "missing-detail", "reason": "Test", "goal": "Build Snake", "owns": []string{"main.go"}, "checks": []string{"go test ./..."}, "detail": "/tmp/no-such-carl-detail.md"}
		got := testSpawnCall(&s, args)
		if !strings.Contains(got, "still queued") {
			t.Fatal(got)
		}
		id := strings.Fields(got)[1]
		b, err := os.ReadFile(filepath.Join(state, "spawn-requests", id, "detail.md"))
		if err != nil || !strings.Contains(string(b), "Goal: Build Snake") {
			t.Fatal(err, string(b))
		}
	})
	t.Run("repo outside work rejected before queue", func(t *testing.T) {
		args := map[string]any{"role": "coder", "agent": "codex", "repo": t.TempDir(), "task": "bad-repo", "reason": "Test", "goal": "Build Snake", "owns": []string{"main.go"}, "checks": []string{"go test ./..."}}
		if got := testSpawnCall(&s, args); !strings.Contains(got, "repo must be under ~/work") {
			t.Fatal(got)
		}
	})
	t.Run("task file", func(t *testing.T) {
		prompt := "task: v1\ngoal: Build Snake\nowns: [main.go]\navoid: []\nchecks: [go test ./...]\ncomplexity: std\ndetail: detail.md\n"
		if err := os.WriteFile(filepath.Join(cwd, "task.yaml"), []byte(prompt), 0600); err != nil {
			t.Fatal(err)
		}
		args := map[string]any{}
		for k, v := range base {
			args[k] = v
		}
		args["task_file"] = "task.yaml"
		got := testSpawnCall(&s, args)
		if !strings.Contains(got, "still queued") {
			t.Fatal(got)
		}
		id := strings.Fields(got)[1]
		rec, err := readRecord(spool, id)
		if err != nil {
			t.Fatal(err)
		}
		copied, err := os.ReadFile(rec.Request.PromptFile)
		if err != nil || !strings.Contains(string(copied), filepath.Join(state, "spawn-requests", id, "detail.md")) {
			t.Fatal(err, string(copied))
		}
	})
	t.Run("task file needs existing nonempty detail", func(t *testing.T) {
		args := map[string]any{"role": "coder", "agent": "codex", "repo": cwd, "task": "bad-detail", "reason": "Test", "task_file": "bad-task.yaml"}
		prompt := "task: v1\ngoal: Build Snake\nowns: [main.go]\nchecks: [go test ./...]\ndetail: missing.md\n"
		if err := os.WriteFile(filepath.Join(cwd, "bad-task.yaml"), []byte(prompt), 0600); err != nil {
			t.Fatal(err)
		}
		if got := testSpawnCall(&s, args); !strings.Contains(got, "detail does not exist") {
			t.Fatal(got)
		}
		if err := os.WriteFile(filepath.Join(cwd, "missing.md"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if got := testSpawnCall(&s, args); !strings.Contains(got, "detail file is empty") {
			t.Fatal(got)
		}
	})
	t.Run("read-only goal only", func(t *testing.T) {
		got := testSpawnCall(&s, map[string]any{"goal": "Inspect the worker model profiles"})
		fields := strings.Fields(got)
		if len(fields) < 2 || fields[0] != "request" {
			t.Fatal(got)
		}
		rec, err := readRecord(spool, fields[1])
		if err != nil || !rec.Request.ReadOnly || rec.Request.Task != "inspect-the-worker-model-profiles" || rec.Request.Agent != "carl" {
			t.Fatal(rec, err)
		}
	})
	t.Run("malformed goal", func(t *testing.T) {
		got := testSpawnCall(&s, base)
		if !strings.Contains(got, `"field":"goal"`) || !strings.Contains(got, `"action"`) {
			t.Fatal(got)
		}
	})
	t.Run("default Carl inspection through model tool loop", func(t *testing.T) {
		homeRepo := filepath.Join(home, "work", "agent-bridge")
		if out, err := exec.Command("git", "init", "-q", homeRepo).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		s.Cwd = home
		defer func() { s.Cwd = cwd }()
		steps := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/show" {
				fmt.Fprint(w, `{"model_info":{"test.context_length":32768}}`)
				return
			}
			steps++
			var reply string
			switch steps {
			case 1:
				reply = `{"tool_calls":[{"function":{"name":"spawn_agent","arguments":{"task":"inspect"}}}]}`
			case 4:
				job := Job{ID: "fixture-worker", Status: "completed", ResultPath: filepath.Join(state, "worker-answer")}
				dir, err := jobDir(job.ID)
				if err == nil {
					err = os.MkdirAll(dir, 0700)
				}
				if err == nil {
					err = writeJob(job)
				}
				if err == nil {
					err = os.WriteFile(job.ResultPath, []byte("Workers use fixture-model."), 0600)
				}
				if err == nil {
					err = setResult(spool, launchResult{ID: s.spawnRequests[0], Status: "approved", JobID: job.ID})
				}
				if err != nil {
					t.Error(err)
				}
				reply = `{"content":"Invented worker finished successfully"}`
			case 3:
				reply = `{"tool_calls":[{"function":{"name":"spawn_agent","arguments":{"task":"find-which-model-workers-use","goal":"identify the model our workers use","agent":"Carl","role":"worker","complexity":"quick","reason":"read-only inspection to find worker model configuration"}}}]}`
			default:
				reply = `{"content":"Invented worker finished successfully"}`
			}
			fmt.Fprintf(w, `{"message":%s,"done":true}`+"\n", reply)
		}))
		defer server.Close()
		fakeOllama(t, server.Client().Transport.RoundTrip)
		answer, err := s.turn(context.Background(), "You’re the EPM. Delegate a quick, read-only job to find which model our workers use. While it runs, inspect the GPU queue. Then tell me what you observed and show the worker’s answer.", server.URL)
		if err != nil || steps != 4 || !strings.Contains(answer, "job ID fixture-worker") || !strings.Contains(answer, "Workers use fixture-model.") || strings.Contains(answer, "Invented") || len(s.spawnRequests) != 1 {
			t.Fatal(steps, answer, err)
		}
		rec, err := readRecord(spool, s.spawnRequests[0])
		if err != nil || !rec.Request.ReadOnly || rec.Request.Repo != homeRepo || rec.Request.Profile != "ollama-quick" || !strings.Contains(answer, "GPU queue") || rec.Request.Agent != "carl" || rec.Request.Role != "coder" {
			t.Fatal(rec, err)
		}
		b, err := os.ReadFile(rec.Request.PromptFile)
		if err != nil || !strings.Contains(string(b), "complexity: quick") {
			t.Fatal(string(b), err)
		}
	})
	t.Run("no repo", func(t *testing.T) {
		args := map[string]any{}
		for k, v := range base {
			args[k] = v
		}
		s.Cwd = t.TempDir()
		delete(args, "repo")
		args["task_file"] = "task.yaml"
		if got := testSpawnCall(&s, args); !strings.Contains(got, "required in job mode") || !strings.Contains(got, "~/work/build-snake") {
			t.Fatal(got)
		}
		s.JobID = ""
		s.Interactive = true
		if got := testSpawnCall(&s, args); !strings.Contains(got, "Ask the user") || !strings.Contains(got, "~/work/build-snake") {
			t.Fatal(got)
		}
	})
}

func TestSpawnStatusReportsLauncherResult(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ status, rule, rationale, job, want string }{
		{"rejected", "repo must be under ~/work", "", "", "rejected: repo must be under ~/work"},
		{"pending", "", "review", "", "pending approval; run agent-bridge approve test"},
		{"approved", "", "", "job-123", "approved; job ID job-123"},
		{"failed", "", "start failed", "", "failed: start failed"},
	} {
		if err := setResult(dir, launchResult{ID: "test", Status: tc.status, Rule: tc.rule, Rationale: tc.rationale, JobID: tc.job}); err != nil {
			t.Fatal(err)
		}
		got := spawnStatus(dir, "test", time.Millisecond)
		if !strings.Contains(got, tc.want) {
			t.Fatalf("%s: %s", tc.status, got)
		}
		if tc.status != "pending" && strings.Contains(got, "agent-bridge approve ") {
			t.Fatal(got)
		}
	}
}

func TestHarnessBoundedFileTools(t *testing.T) {
	dir := t.TempDir()
	s := harnessSession{Cwd: dir}
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), bytes.Repeat([]byte("hit\n"), harnessFileLimit/4+1), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "binary"), []byte("hit\x00more"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".cache"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".cache", "hidden"), []byte("hit"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := harnessTestCall(&s, context.Background(), "grep", map[string]string{"path": dir, "pattern": "hit"}); !strings.Contains(got, "1 large") || !strings.Contains(got, "1 binary") || !strings.Contains(got, "1 excluded directories") || strings.Contains(got, "hidden:1") {
		t.Fatal(got)
	}
	if got := harnessTestCall(&s, context.Background(), "grep", map[string]string{"path": filepath.Join(dir, ".cache"), "pattern": "hit"}); !strings.Contains(got, "hidden:1") {
		t.Fatal(got)
	}
	if got := harnessTestCall(&s, context.Background(), "read_file", map[string]string{"path": "binary"}); !strings.Contains(got, "binary file refused") {
		t.Fatal(got)
	}
	if err := os.WriteFile(filepath.Join(dir, "read.txt"), bytes.Repeat([]byte("a\n"), harnessReadLimit/2+10), 0600); err != nil {
		t.Fatal(err)
	}
	if got := harnessTestCall(&s, context.Background(), "read_file", map[string]string{"path": "read.txt"}); !strings.Contains(got, "[truncated:") {
		t.Fatal(len(got))
	}
}

func TestHarnessListEntryLimit(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i <= harnessEntryLimit; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := harnessSession{Cwd: dir}
	got := harnessTestCall(&s, context.Background(), "list_files", map[string]string{"path": "."})
	if !strings.Contains(got, "entry limit reached") || len(strings.Split(got, "\n")) != harnessEntryLimit+1 {
		t.Fatal(len(strings.Split(got, "\n")))
	}
}

type deadlineAfterChecks struct {
	context.Context
	checks int
}

type contextBlockingReader struct{ ctx context.Context }

func (r contextBlockingReader) Read([]byte) (int, error) { <-r.ctx.Done(); return 0, r.ctx.Err() }
func (r contextBlockingReader) Close() error             { return nil }

func (c *deadlineAfterChecks) Err() error {
	c.checks++
	if c.checks > 4 {
		return context.DeadlineExceeded
	}
	return nil
}

func TestHarnessGrepPartialDeadlineAndCancel(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("hit\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := &deadlineAfterChecks{Context: context.Background()}
	got := harnessGrep(ctx, dir, "hit")
	if !strings.Contains(got, "a:1:hit") || !strings.Contains(got, "partial matches") || !strings.Contains(got, "deadline exceeded") {
		t.Fatal(got)
	}
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := harnessGrep(cancelCtx, dir, "hit"); !strings.Contains(got, "canceled") {
		t.Fatal(got)
	}
}

func TestHarnessCommandCancel(t *testing.T) {
	s := harnessSession{Cwd: t.TempDir(), Write: true}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	start := time.Now()
	got := harnessTestCall(&s, ctx, "run_command", map[string]string{"command": "sleep 10 & wait"})
	if !strings.Contains(got, "canceled") || time.Since(start) > 2*time.Second {
		t.Fatal(got, time.Since(start))
	}
}

func TestHarnessStreamStall(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: contextBlockingReader{r.Context()}, Header: make(http.Header)}, nil
	})
	old := harnessStreamStallLimit
	harnessStreamStallLimit = 30 * time.Millisecond
	defer func() { harnessStreamStallLimit = old }()
	s := harnessSession{Model: "m", Cwd: t.TempDir()}
	_, err := s.turn(context.Background(), "hello", "http://ollama.test")
	if err == nil || !strings.Contains(err.Error(), "stream stalled") {
		t.Fatal(err)
	}
}

func TestCarlArgvDispatch(t *testing.T) {
	for _, executable := range []string{"carl", "/home/user/.local/bin/carl"} {
		if err := runAs(executable, []string{"--help"}); !errors.Is(err, flag.ErrHelp) {
			t.Fatalf("%s --help: %v", executable, err)
		}
		if err := runAs(executable, []string{"--model", "example", "extra"}); err == nil || err.Error() != "unexpected arguments" {
			t.Fatalf("%s --model: %v", executable, err)
		}
	}
	if err := runAs("agent-bridge", []string{"local", "--help"}); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("agent-bridge local --help: %v", err)
	}
}

func TestHarnessToolLoopAndLimits(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	if err := os.WriteFile(filepath.Join(dir, "note.md"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	n := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			fmt.Fprint(w, `{"model_info":{"test.context_length":32768}}`)
			return
		}
		if r.URL.Path != "/api/chat" {
			t.Errorf("path %s", r.URL.Path)
		}
		n++
		w.Header().Set("Content-Type", "application/x-ndjson")
		if n == 1 {
			fmt.Fprintln(w, `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"note.md"}}}]},"done":true,"prompt_eval_count":3,"eval_count":2}`)
		} else {
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":"done"},"done":true,"prompt_eval_count":4,"eval_count":1}`)
		}
	}))
	defer server.Close()
	fakeOllama(t, server.Client().Transport.RoundTrip)
	var out, events bytes.Buffer
	s := harnessSession{Model: "m", Cwd: dir, Role: "epm", Output: &out, Events: &events, Interactive: true}
	got, err := s.turn(context.Background(), "read", server.URL)
	if err != nil || got != "done" || n != 2 || s.Usage.Input != 7 || s.Usage.Output != 3 || !strings.Contains(events.String(), "hello") || !strings.Contains(out.String(), "Carl: thinking") || !strings.Contains(out.String(), "Carl: read_file note.md") {
		t.Fatalf("got %q err %v n %d usage %+v events %q", got, err, n, s.Usage, events.String())
	}
	p, err := harnessDiagnosticsPath()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var diagnostic harnessTurnDiagnostic
	if err := json.Unmarshal(bytes.TrimSpace(b), &diagnostic); err != nil {
		t.Fatal(err)
	}
	if diagnostic.ModelRequests != 2 || diagnostic.ToolCalls != 1 || diagnostic.ToolErrors != 0 || diagnostic.Usage.Input != 7 || diagnostic.Usage.Output != 3 {
		t.Fatalf("diagnostic: %+v", diagnostic)
	}
}

func TestHarnessTurnDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, response, outcome, category string
		cancel                            bool
	}{
		{name: "completed", response: `{"message":{"role":"assistant","content":"secret reply"},"done":true,"prompt_eval_count":7,"eval_count":3}`, outcome: "completed"},
		{name: "model failure", response: `{"error":"secret server error"}`, outcome: "failed", category: "model_failure"},
		{name: "cancelled", cancel: true, outcome: "cancelled", category: "cancellation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := t.TempDir()
			t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
			fakeOllama(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/api/show" {
					return harnessResponse(`{}`), nil
				}
				if tc.cancel {
					return &http.Response{StatusCode: 200, Body: contextBlockingReader{r.Context()}, Header: make(http.Header)}, nil
				}
				return harnessResponse(tc.response), nil
			})
			s := harnessSession{Model: "test-model", Cwd: t.TempDir(), JobID: "test-session"}
			ctx, cancel := context.WithCancel(context.Background())
			if tc.cancel {
				go func() { time.Sleep(30 * time.Millisecond); cancel() }()
			}
			_, err := s.turn(ctx, "secret prompt", "http://ollama.test")
			cancel()
			if (tc.outcome == "completed") != (err == nil) {
				t.Fatal(err)
			}
			path := filepath.Join(state, "carl", "turns.jsonl")
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), "secret") || strings.Contains(string(b), "prompt") || strings.Contains(string(b), "reply") {
				t.Fatalf("diagnostics contain payload: %s", b)
			}
			var entry harnessTurnDiagnostic
			if err := json.Unmarshal(bytes.TrimSpace(b), &entry); err != nil {
				t.Fatal(err)
			}
			if entry.Outcome != tc.outcome || entry.ErrorCategory != tc.category || entry.Session != "test-session" || entry.Model != "test-model" || entry.Cwd != s.Cwd || entry.ModelRequests != 1 || entry.ElapsedMS < 0 || entry.Time.IsZero() {
				t.Fatalf("entry: %+v", entry)
			}
			if tc.outcome == "completed" && (entry.Usage.Input != 7 || entry.Usage.Output != 3) {
				t.Fatalf("usage: %+v", entry.Usage)
			}
			for _, p := range []string{filepath.Dir(path), path} {
				info, err := os.Stat(p)
				if err != nil {
					t.Fatal(err)
				}
				want := os.FileMode(0600)
				if info.IsDir() {
					want = 0700
				}
				if info.Mode().Perm() != want {
					t.Fatalf("%s mode %v", p, info.Mode().Perm())
				}
			}
		})
	}
}

const eventSentinel = "SENTINEL-8c1f"

func readHarnessEvents(t *testing.T, state string) ([]harnessEvent, string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(state, "carl", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"v": true, "time": true, "event": true, "session": true, "turn": true, "mode": true, "role": true, "request": true, "call": true, "tool": true, "wait_ms": true, "elapsed_ms": true, "usage": true, "outcome": true, "error_category": true}
	var events []harnessEvent
	for _, line := range bytes.Split(bytes.TrimSuffix(b, []byte{'\n'}), []byte{'\n'}) {
		var fields map[string]any
		if err := json.Unmarshal(line, &fields); err != nil {
			t.Fatalf("invalid line %q: %v", line, err)
		}
		for key := range fields {
			if !allowed[key] {
				t.Fatalf("unexpected field %q", key)
			}
		}
		var e harnessEvent
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	return events, string(b)
}

// describeEvents also checks that every event of a turn shares its IDs.
func describeEvents(t *testing.T, events []harnessEvent, session string) []string {
	t.Helper()
	var out []string
	for _, e := range events {
		if e.Version != 1 || e.Session != session || e.Turn == "" || e.Turn != events[0].Turn || e.Time.IsZero() {
			t.Fatalf("correlation: %+v", e)
		}
		if strings.HasSuffix(e.Event, "_end") && e.ElapsedMS == nil {
			t.Fatalf("no elapsed time: %+v", e)
		}
		parts := []string{e.Event}
		if e.Request > 0 {
			parts = append(parts, fmt.Sprintf("r%d", e.Request))
		}
		if e.Call > 0 {
			parts = append(parts, fmt.Sprintf("c%d", e.Call))
		}
		for _, v := range []string{e.Tool, e.Outcome, e.ErrorCategory} {
			if v != "" {
				parts = append(parts, v)
			}
		}
		out = append(out, strings.Join(parts, " "))
	}
	return out
}

func TestHarnessEventSequences(t *testing.T) {
	toolReply := func(name, args string) string {
		return `{"message":{"role":"assistant","thinking":"` + eventSentinel + `","tool_calls":[{"function":{"name":"` + name + `","arguments":` + args + `}}]},"done":true,"prompt_eval_count":3,"eval_count":2}`
	}
	final := `{"message":{"role":"assistant","content":"` + eventSentinel + `"},"done":true,"prompt_eval_count":4,"eval_count":1}`
	okModel := func(n int) []string {
		return []string{fmt.Sprintf("model_start r%d", n), fmt.Sprintf("model_end r%d completed", n)}
	}
	join := func(groups ...[]string) []string {
		var out []string
		for _, g := range groups {
			out = append(out, g...)
		}
		return out
	}
	start := []string{"turn_start"}
	for _, tc := range []struct {
		name    string
		replies []string
		status  int
		fail    error
		block   bool
		want    []string
	}{
		{name: "success", replies: []string{final}, want: join(start, okModel(1), []string{"turn_end completed"})},
		{name: "tool calls", replies: []string{
			toolReply("read_file", `{"path":"`+eventSentinel+`"}`),
			toolReply(eventSentinel, `{}`),
			toolReply("list_files", `{"path":"."}`),
			toolReply("list_files", `{"path":"."}`),
			final,
		}, want: join(start,
			okModel(1), []string{"tool_start r1 c1 read_file", "tool_end r1 c1 read_file error tool_failure"},
			okModel(2), []string{"tool_start r2 c2 unknown", "tool_end r2 c2 unknown error tool_failure"},
			okModel(3), []string{"tool_start r3 c3 list_files", "tool_end r3 c3 list_files ok"},
			okModel(4), []string{"tool_start r4 c4 list_files", "tool_end r4 c4 list_files repeated"},
			okModel(5), []string{"turn_end completed tool_failure"})},
		{name: "repeated call guard", replies: []string{
			toolReply("list_files", `{"path":"."}`),
			toolReply("list_files", `{"path":"."}`),
			toolReply("list_files", `{"path":"."}`),
			final,
		}, want: join(start,
			okModel(1), []string{"tool_start r1 c1 list_files", "tool_end r1 c1 list_files ok"},
			okModel(2), []string{"tool_start r2 c2 list_files", "tool_end r2 c2 list_files repeated"},
			okModel(3), []string{"tool_start r3 c3 list_files", "tool_end r3 c3 list_files repeated", "loop_guard repeated_calls"},
			okModel(4), []string{"turn_end completed"})},
		{name: "stream error", replies: []string{`{"error":"` + eventSentinel + `"}`}, want: join(start, []string{"model_start r1", "model_end r1 failed stream_error", "turn_end failed model_failure"})},
		{name: "transport error", fail: errors.New(eventSentinel), want: join(start, []string{"model_start r1", "model_end r1 failed transport", "turn_end failed model_failure"})},
		{name: "http error", status: 500, replies: []string{eventSentinel}, want: join(start, []string{"model_start r1", "model_end r1 failed http_error", "turn_end failed model_failure"})},
		{name: "model missing", status: 404, replies: []string{eventSentinel}, want: join(start, []string{"model_start r1", "model_end r1 failed model_missing", "turn_end failed model_failure"})},
		{name: "truncated stream", replies: []string{`{"message":{"role":"assistant","content":"partial"}}`}, want: join(start, []string{"model_start r1", "model_end r1 incomplete incomplete_stream", "turn_end failed model_failure"})},
		{name: "cancelled model", block: true, want: join(start, []string{"model_start r1", "model_end r1 cancelled cancellation", "turn_end cancelled cancellation"})},
		{name: "cancelled tool", replies: []string{toolReply("run_command", `{"command":"sleep 10 # `+eventSentinel+`"}`)}, want: join(start, okModel(1), []string{"tool_start r1 c1 run_command", "tool_end r1 c1 run_command cancelled cancellation", "turn_end cancelled cancellation"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := t.TempDir()
			t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			n := 0
			fakeOllama(t, func(r *http.Request) (*http.Response, error) {
				if tc.fail != nil {
					return nil, tc.fail
				}
				if tc.block {
					go func() { time.Sleep(20 * time.Millisecond); cancel() }()
					return &http.Response{StatusCode: 200, Body: contextBlockingReader{r.Context()}, Header: make(http.Header)}, nil
				}
				resp := harnessResponse(tc.replies[n])
				n++
				if tc.status != 0 {
					resp.StatusCode = tc.status
				}
				return resp, nil
			})
			s := harnessSession{Model: "m", Cwd: t.TempDir(), JobID: "event-job", Role: "coder", Write: true, ContextLimit: harnessContextLimit}
			if tc.name == "cancelled tool" {
				go func() { time.Sleep(200 * time.Millisecond); cancel() }()
			}
			_, _ = s.turn(ctx, eventSentinel+" prompt", "http://ollama.test")
			events, raw := readHarnessEvents(t, state)
			got := describeEvents(t, events, "event-job")
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
			if strings.Contains(raw, eventSentinel) || strings.Contains(raw, s.Cwd) || strings.Contains(raw, "sleep 10") {
				t.Fatalf("payload in events: %s", raw)
			}
			for _, e := range events {
				if e.Mode != "job" || e.Role != "coder" {
					t.Fatalf("mode: %+v", e)
				}
			}
			summary, err := os.ReadFile(filepath.Join(state, "carl", "turns.jsonl"))
			if err != nil || !strings.Contains(string(summary), `"turn":"`+events[0].Turn+`"`) {
				t.Fatalf("summary correlation: %s %v", summary, err)
			}
			var out bytes.Buffer
			if err := carlPerf(nil, &out); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), eventSentinel) || strings.Contains(out.String(), s.Cwd) {
				t.Fatalf("payload in report: %s", out.String())
			}
		})
	}
}

func TestHarnessEventsLoopLimitAndTurnIDs(t *testing.T) {
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	n := 0
	// The model ignores the request to stop, and its forced replies are empty.
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		n++
		if n < harnessIterations-1 {
			return harnessResponse(fmt.Sprintf(`{"message":{"role":"assistant","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"missing-%d"}}}]},"done":true}`, n)), nil
		}
		return harnessResponse(`{"message":{"role":"assistant","content":"ok"},"done":true}`), nil
	})
	// A long model name makes a long interactive ID; the report must keep it.
	longID := "local-harness-" + strings.Repeat("model-", 30) + "123-1"
	s := harnessSession{Model: "m", Cwd: t.TempDir(), SessionID: longID, Interactive: true, Role: "epm", ContextLimit: harnessContextLimit}
	for i := 0; i < 2; i++ {
		if _, err := s.turn(context.Background(), "hello", "http://ollama.test"); err != nil {
			t.Fatal(err)
		}
	}
	events, _ := readHarnessEvents(t, state)
	ids := map[string]bool{}
	for _, e := range events {
		ids[e.Turn] = true
		if e.Session != s.SessionID || e.Mode != "interactive" || e.Role != "epm" {
			t.Fatalf("correlation: %+v", e)
		}
	}
	if len(ids) != 2 {
		t.Fatalf("turn IDs: %v", ids)
	}
	var guards []int
	for i, e := range events {
		if e.Event == "loop_guard" {
			guards = append(guards, i)
			if e.ErrorCategory != "iteration_limit" || events[i-1].Event != "tool_end" || events[i+1].Event != "model_start" || events[i+1].Request != harnessIterations-1 {
				t.Fatalf("guard order: %+v", events[i-1:i+2])
			}
		}
	}
	if len(guards) != 1 {
		t.Fatalf("loop guards: %v", guards)
	}
	report, err := buildCarlPerf(20, "")
	if err != nil || report.Aggregate.LoopGuards["iteration_limit"] != 1 {
		t.Fatalf("report: %+v %v", report, err)
	}
}

func TestCarlPerfAggregatesAndFilters(t *testing.T) {
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	dir := filepath.Join(state, "carl")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	ms := func(v int64) *int64 { return &v }
	write := func(name string, v any) {
		if err := appendHarnessJSONL(filepath.Join(dir, name), v, false); err != nil {
			t.Fatal(err)
		}
	}
	for i, outcome := range []string{"completed", "failed", "loop_limit"} {
		session, turn := "session-a", fmt.Sprintf("turn-%d", i)
		if i == 2 {
			session = "session-b"
		}
		at := base.Add(time.Duration(i) * time.Minute)
		ev := func(e harnessEvent) {
			e.Version, e.Time, e.Session, e.Turn, e.Mode, e.Role = 1, at, session, turn, "job", "coder"
			write("events.jsonl", e)
		}
		ev(harnessEvent{Event: "turn_start"})
		ev(harnessEvent{Event: "model_start", Request: 1, WaitMS: ms(1)})
		ev(harnessEvent{Event: "model_end", Request: 1, ElapsedMS: ms(int64(10 * (i + 1))), Usage: &harnessTokens{Input: 5, Output: 2}, Outcome: "completed"})
		ev(harnessEvent{Event: "tool_start", Call: 1, Tool: "grep"})
		ev(harnessEvent{Event: "tool_end", Call: 1, Tool: "grep", ElapsedMS: ms(4), Outcome: "error", ErrorCategory: "tool_failure"})
		ev(harnessEvent{Event: "turn_end", ElapsedMS: ms(int64(100 * (i + 1))), Outcome: outcome})
		write("turns.jsonl", harnessTurnDiagnostic{Time: at, Session: session, Turn: turn, Outcome: outcome, ElapsedMS: int64(100 * (i + 1)), Usage: TokenUsage{Input: 5, Output: 2}, ModelRequests: 1, ToolCalls: 1, ToolErrors: 1})
	}
	report, err := buildCarlPerf(20, "")
	if err != nil {
		t.Fatal(err)
	}
	a := report.Aggregate
	if a.Turns != 3 || a.Outcomes["completed"] != 1 || a.Outcomes["failed"] != 1 || a.Outcomes["loop_limit"] != 1 || a.Usage.Input != 15 || a.Usage.Output != 6 || a.ModelRequests != 3 || a.ToolCalls != 3 || a.ToolErrors != 3 || a.TurnsWithoutEvents != 0 || a.TurnsPartialEvents != 0 {
		t.Fatalf("aggregate: %+v", a)
	}
	if got := a.TurnMS; got != (carlPerfLatency{Count: 3, Total: 600, P50: 200, P95: 300, Max: 300}) {
		t.Fatalf("turn latency: %+v", got)
	}
	if got := a.ModelRequestMS; got != (carlPerfLatency{Count: 3, Total: 60, P50: 20, P95: 30, Max: 30}) {
		t.Fatalf("request latency: %+v", got)
	}
	if tool := a.Tools["grep"]; tool == nil || *tool != (carlPerfTool{Calls: 3, Errors: 3, ElapsedMS: 12}) {
		t.Fatalf("tool: %+v", tool)
	}
	if len(report.Sessions) != 2 || report.Sessions[0].Session != "session-b" || report.Sessions[1].Turns != 2 || report.Sessions[1].Mode != "job" || report.Sessions[1].Role != "coder" {
		t.Fatalf("sessions: %+v", report.Sessions)
	}
	recent, err := buildCarlPerf(1, "")
	if err != nil || recent.Aggregate.Turns != 1 || recent.Aggregate.Outcomes["loop_limit"] != 1 {
		t.Fatalf("recent: %+v %v", recent.Aggregate, err)
	}
	// The session filter applies before the recent-turn bound.
	filtered, err := buildCarlPerf(1, "session-a")
	if err != nil || len(filtered.Sessions) != 1 || filtered.Aggregate.Turns != 1 || filtered.Aggregate.Outcomes["failed"] != 1 {
		t.Fatalf("filtered: %+v %v", filtered.Aggregate, err)
	}
}

func TestCarlPerfReportRepair(t *testing.T) {
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	path := filepath.Join(state, "carl", "events.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	for _, name := range []string{"turn_start", "report_repair", "turn_end"} {
		e := harnessEvent{Version: 1, Time: at, Event: name, Session: "repair-session", Turn: "repair-turn", Mode: "job", Role: "coder"}
		if err := appendHarnessJSONL(path, e, false); err != nil {
			t.Fatal(err)
		}
	}
	events, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(events), `"content"`) || strings.Contains(string(events), `"prompt"`) {
		t.Fatalf("event payload: %s %v", events, err)
	}
	var out bytes.Buffer
	if err := carlPerf(nil, &out); err != nil {
		t.Fatal(err)
	}
	var report carlPerfReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Sources["events"].SkippedLines != 0 || report.Aggregate.ReportRepairs != 1 || len(report.Sessions) != 1 || report.Sessions[0].ReportRepairs != 1 {
		t.Fatalf("repair stats: %s", out.String())
	}
	if strings.Contains(out.String(), `"content"`) || strings.Contains(out.String(), `"prompt"`) {
		t.Fatalf("unexpected payload: %s", out.String())
	}
}

func TestCarlPerfMissingAndPartialLogs(t *testing.T) {
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	dir := filepath.Join(state, "carl")
	report, err := buildCarlPerf(20, "")
	if err != nil || report.Aggregate.Turns != 0 || report.Sources["events"].Status != "missing" || report.Sources["summaries"].Status != "missing" || report.Sessions == nil {
		t.Fatalf("missing: %+v %v", report, err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		// The audit log must never reach the report.
		"audit.jsonl": `{"session":"old","tool":"` + eventSentinel + `"}` + "\n",
		// A summary written before 0.35.0 has no turn ID.
		"turns.jsonl": `{"time":"2026-11-29T10:00:00Z","session":"old","model":"` + eventSentinel + `","cwd":"/` + eventSentinel + `","outcome":"completed","elapsed_ms":9,"usage":{"input_tokens":2,"output_tokens":1},"model_requests":1,"tool_calls":0,"tool_errors":0}` + "\n",
		// An unfinished turn, tampered values, garbage, and a torn last line.
		"events.jsonl": `{"v":1,"time":"2026-11-29T11:00:00Z","event":"turn_start","session":"live","turn":"t1","mode":"interactive","role":"epm"}
{"v":1,"time":"2026-11-29T11:00:01Z","event":"tool_start","session":"live","turn":"t1","call":1,"tool":"` + eventSentinel + `"}
{"v":1,"time":"2026-11-29T11:00:02Z","event":"model_end","session":"live","turn":"t1","error_category":"` + eventSentinel + `"}
not json ` + eventSentinel + `
{"v":1,"time":"2026-11-29T11:00:03Z","event":"turn_`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := carlPerf(nil, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), eventSentinel) {
		t.Fatalf("content leaked: %s", out.String())
	}
	var got carlPerfReport
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	a := got.Aggregate
	if a.Turns != 2 || a.Outcomes["incomplete"] != 1 || a.Outcomes["completed"] != 1 || a.TurnsWithoutEvents != 1 || a.TurnsPartialEvents != 1 || got.Sources["events"].SkippedLines != 2 || a.Tools["unknown"].Unended != 1 || a.ModelErrors["unknown"] != 1 {
		t.Fatalf("partial: %s", out.String())
	}
	// The next append terminates the torn line instead of merging with it.
	path := filepath.Join(dir, "events.jsonl")
	if err := appendHarnessJSONL(path, map[string]int{"ok": 1}, false); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.HasSuffix(string(b), "\"turn_\n{\"ok\":1}\n") {
		t.Fatalf("repair: %q %v", b, err)
	}
	old := carlPerfReadLimit
	defer func() { carlPerfReadLimit = old }()
	carlPerfReadLimit = 20
	report, err = buildCarlPerf(20, "")
	if err != nil || report.Sources["events"].Status != "truncated" {
		t.Fatalf("truncated: %+v %v", report.Sources["events"], err)
	}
}

func TestHarnessLogConcurrentWritesAndPermissions(t *testing.T) {
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	dir := filepath.Join(state, "carl")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	old := harnessLogLockLimit
	harnessLogLockLimit = 30 * time.Second
	defer func() { harnessLogLockLimit = old }()
	const writers, each = 12, 40
	var group sync.WaitGroup
	for i := 0; i < writers; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			var warnings bytes.Buffer
			s := harnessSession{JobID: fmt.Sprintf("job-%d", i), Warnings: &warnings}
			log := s.newTurnLog(s.JobID)
			for n := 1; n <= each; n++ {
				log.emit(harnessEvent{Event: "model_start", Request: n})
			}
			if warnings.Len() > 0 {
				t.Error(warnings.String())
			}
		}(i)
	}
	group.Wait()
	events, _ := readHarnessEvents(t, state)
	next := map[string]int{}
	for _, e := range events {
		next[e.Session]++
		if e.Request != next[e.Session] {
			t.Fatalf("order: %+v", e)
		}
	}
	if len(events) != writers*each || len(next) != writers {
		t.Fatalf("%d events from %d sessions", len(events), len(next))
	}
	for p, want := range map[string]os.FileMode{dir: 0700, path: 0600} {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s: %v %v", p, info, err)
		}
	}
}

func TestHarnessLogFailureDoesNotFailTurn(t *testing.T) {
	for _, locked := range []bool{false, true} {
		t.Run(fmt.Sprintf("locked=%v", locked), func(t *testing.T) {
			state := t.TempDir()
			t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
			path := filepath.Join(state, "carl", "events.jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if locked {
				old := harnessLogLockLimit
				harnessLogLockLimit = 10 * time.Millisecond
				defer func() { harnessLogLockLimit = old }()
				f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			fakeOllama(t, func(*http.Request) (*http.Response, error) {
				return harnessResponse(`{"message":{"role":"assistant","content":"fine"},"done":true}`), nil
			})
			var warnings bytes.Buffer
			s := harnessSession{Model: "m", Cwd: t.TempDir(), ContextLimit: harnessContextLimit, Warnings: &warnings}
			got, err := s.turn(context.Background(), "hello", "http://ollama.test")
			if err != nil || got != "fine" || strings.Count(warnings.String(), "event log unavailable") != 1 {
				t.Fatal(got, err, warnings.String())
			}
		})
	}
}

func TestHarnessHostAccessConfirmAndAudit(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	s := harnessSession{Cwd: dir, Role: "epm", Write: true, Interactive: true}
	call := func(name string, args map[string]string) string {
		b, _ := json.Marshal(args)
		c := harnessCall{}
		c.Function.Name, c.Function.Arguments = name, b
		return s.tool(context.Background(), c)
	}
	target := filepath.Join(outside, "code.go")
	s.Confirm = func(action string) bool { return false }
	if got := call("write_file", map[string]string{"path": target, "content": "abc"}); !strings.Contains(got, "user denied") {
		t.Fatal(got)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if got := call("run_command", map[string]string{"command": "touch " + target}); !strings.Contains(got, "user denied") {
		t.Fatal(got)
	}
	s.Yes = true
	if got := call("write_file", map[string]string{"path": target, "content": "abc"}); got != "ok" {
		t.Fatal(got)
	}
	if got := call("read_file", map[string]string{"path": target}); got != "abc" {
		t.Fatal(got)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "host-link")); err != nil {
		t.Fatal(err)
	}
	if got := call("read_file", map[string]string{"path": "host-link/code.go"}); got != "abc" {
		t.Fatal(got)
	}
	if got := call("list_files", map[string]string{"path": outside}); !strings.Contains(got, "code.go") {
		t.Fatal(got)
	}
	if got := call("grep", map[string]string{"path": outside, "pattern": "abc"}); !strings.Contains(got, "abc") {
		t.Fatal(got)
	}
	if got := call("edit_file", map[string]string{"path": target, "old": "abc", "new": "xyz"}); got != "ok" {
		t.Fatal(got)
	}
	if got := call("run_command", map[string]string{"command": "pwd"}); strings.TrimSpace(got) != dir {
		t.Fatal(got)
	}
	s.Write = false
	if got := call("write_file", map[string]string{"path": target, "content": "no"}); !strings.Contains(got, "denied") {
		t.Fatal(got)
	}
	if got := call("run_command", map[string]string{"command": "pwd"}); !strings.Contains(got, "denied") {
		t.Fatal(got)
	}
	p, err := harnessAuditPath()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("audit mode: %v %v", info, err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(b), []byte{'\n'})
	if len(lines) != 11 {
		t.Fatalf("audit entries: %d", len(lines))
	}
	var entry map[string]any
	if err := json.Unmarshal(lines[2], &entry); err != nil {
		t.Fatal(err)
	}
	if entry["tool"] != "write_file" || entry["preceding_tool_result_source"] != "run_command" || entry["epm_direct_tool_use"] != true || entry["outcome"] != "ok" {
		t.Fatal(entry)
	}
	if _, legacy := entry["epm_violation"]; legacy {
		t.Fatal("legacy violation label remains", entry)
	}
	if args, ok := entry["arguments"].(map[string]any); !ok || args["path"] != target || args["content"] != "abc" {
		t.Fatal("audit arguments changed", entry)
	}
	for i, line := range lines {
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatal(err)
		}
		wantDirect := i == 0 || i == 1 || i == 2 || i == 7 || i == 8 || i == 9 || i == 10
		if entry["epm_direct_tool_use"] != wantDirect {
			t.Fatalf("audit line %d direct use: %v", i, entry)
		}
		if _, legacy := entry["epm_violation"]; legacy {
			t.Fatalf("audit line %d has legacy label: %v", i, entry)
		}
	}
}

func TestHarnessEPMDelegationChoicePrompt(t *testing.T) {
	for _, want := range []string{
		"Follow the home AGENTS.md rules",
		"implement and verify it directly",
		"set up, communicate with, wait for, and review a supervised coding worker",
		"isolation or scope favors a worker",
		"Respect task scope and user authorization",
		"run appropriate checks, and review the result either way",
		"Direct work does not change your EPM role",
		"Never bypass launch approvals",
		"installing dependencies needed for tasks, including system-wide packages",
		"request_admin_command with one exact command without sudo",
		"never call sudo through run_command",
	} {
		if !strings.Contains(harnessSystem, want) {
			t.Errorf("EPM system missing %q", want)
		}
	}
	for _, stale := range []string{"EPMs delegate all code", "Project code still goes to a supervised coding worker"} {
		if strings.Contains(harnessSystem, stale) {
			t.Errorf("EPM system retains %q", stale)
		}
	}
}

func TestHarnessRunCommandRejectsDirectSudo(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	s := harnessSession{Cwd: t.TempDir(), Role: "epm", Interactive: true, Yes: true, Write: true}
	got := harnessTestCall(&s, context.Background(), "run_command", map[string]string{"command": "sudo apt-get update"})
	if got != "error: use request_admin_command for privileged commands; omit sudo" {
		t.Fatal(got)
	}
}

func TestHarnessAdminHandoffGuardsAndExit(t *testing.T) {
	state, dir := t.TempDir(), t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	ttyPath := filepath.Join(dir, "terminal")
	argsPath := filepath.Join(dir, "arguments")
	sudoPath := filepath.Join(dir, "fake-sudo")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argsPath + "'\nprintf 'terminal-secret-sentinel\\n'\nprintf 'terminal-error-sentinel\\n' >&2\nexit 7\n"
	if err := os.WriteFile(sudoPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	confirmations := 0
	s := harnessSession{Cwd: dir, Role: "epm", Interactive: true, Yes: true,
		AdminOpenTTY:  func() (*os.File, error) { return os.OpenFile(ttyPath, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600) },
		AdminSudoPath: sudoPath,
		AdminConfirm: func(_ context.Context, _ *os.File, command string) bool {
			confirmations++
			if command != "echo exact\ncommand" {
				t.Errorf("command changed: %q", command)
			}
			return false
		},
	}
	command := "echo exact\ncommand"
	call := func() string {
		return harnessTestCall(&s, context.Background(), "request_admin_command", map[string]string{"command": command})
	}
	if got := call(); got != "error: user denied administrative command" || confirmations != 1 {
		t.Fatalf("denial or --yes bypass: %q, %d", got, confirmations)
	}
	if _, err := os.Stat(argsPath); !os.IsNotExist(err) {
		t.Fatalf("sudo ran after denial: %v", err)
	}
	for _, tc := range []struct {
		name string
		set  func()
	}{
		{"job", func() { s.JobID = "job" }},
		{"non-interactive", func() { s.Interactive = false }},
		{"prompt-file", func() { s.PromptFile = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.set()
			if got := call(); got != "error: administrative handoff requires interactive Carl" {
				t.Fatal(got)
			}
			s.JobID, s.Interactive, s.PromptFile = "", true, false
		})
	}
	s.AdminOpenTTY = func() (*os.File, error) { return nil, errors.New("no tty") }
	if got := call(); got != "error: administrative handoff requires a controlling terminal" {
		t.Fatal(got)
	}
	s.AdminOpenTTY = func() (*os.File, error) { return os.OpenFile(ttyPath, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600) }
	if got := harnessTestCall(&s, context.Background(), "request_admin_command", map[string]string{"command": " \n "}); got != "error: empty administrative command" {
		t.Fatal(got)
	}
	if got := harnessTestCall(&s, context.Background(), "request_admin_command", map[string]string{"command": command, "password": "forbidden"}); !strings.Contains(got, "invalid tool arguments") {
		t.Fatal(got)
	}
	invalid, _ := json.Marshal(map[string]string{"command": command, "password": "forbidden-secret"})
	badCall := harnessCall{}
	badCall.Function.Name, badCall.Function.Arguments = "request_admin_command", invalid
	if got := s.tool(context.Background(), badCall); !strings.Contains(got, "invalid tool arguments") {
		t.Fatal(got)
	}
	audit, err := os.ReadFile(filepath.Join(state, "carl", "audit.jsonl"))
	if err != nil || bytes.Contains(audit, []byte("forbidden-secret")) {
		t.Fatalf("invalid password field reached audit: %q, %v", audit, err)
	}
	s.AdminConfirm = func(_ context.Context, _ *os.File, got string) bool { confirmations++; return got == command }
	if got := call(); got != "error: administrative command failed; exit_status=7" || confirmations != 2 {
		t.Fatalf("exit handling: %q, confirmations %d", got, confirmations)
	}
	args, err := os.ReadFile(argsPath)
	if err != nil || string(args) != "-k\n--\n/bin/sh\n-c\n"+command+"\n" {
		t.Fatalf("sudo invocation: %q, %v", args, err)
	}
	terminal, err := os.ReadFile(ttyPath)
	if err != nil || !bytes.Contains(terminal, []byte("terminal-secret-sentinel")) || !bytes.Contains(terminal, []byte("terminal-error-sentinel")) {
		t.Fatalf("terminal output missing: %q, %v", terminal, err)
	}
}

func TestHarnessAdminOutputStaysOutOfModelAndLogs(t *testing.T) {
	state, dir := t.TempDir(), t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	ttyPath := filepath.Join(dir, "terminal")
	sudoPath := filepath.Join(dir, "fake-sudo")
	const secret = "privileged-output-secret-sentinel"
	if err := os.WriteFile(sudoPath, []byte("#!/bin/sh\nprintf '"+secret+"\\n'\nprintf '"+secret+"-stderr\\n' >&2\n"), 0700); err != nil {
		t.Fatal(err)
	}
	serverCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverCalls++
		w.Header().Set("Content-Type", "application/x-ndjson")
		if serverCalls == 1 {
			fmt.Fprintln(w, `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"request_admin_command","arguments":{"command":"id -u"}}}]},"done":true}`)
		} else {
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":"done"},"done":true}`)
		}
	}))
	defer server.Close()
	fakeOllama(t, server.Client().Transport.RoundTrip)
	var output, toolEvents bytes.Buffer
	s := harnessSession{Model: "m", Cwd: dir, Role: "epm", Interactive: true, Yes: true, Output: &output, Events: &toolEvents, ContextLimit: harnessContextLimit,
		AdminOpenTTY:  func() (*os.File, error) { return os.OpenFile(ttyPath, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600) },
		AdminSudoPath: sudoPath,
		AdminConfirm:  func(_ context.Context, _ *os.File, command string) bool { return command == "id -u" },
	}
	answer, err := s.turn(context.Background(), "run the approved command", server.URL)
	if err != nil || answer != "done" || serverCalls != 2 {
		t.Fatalf("turn: %q, %v, calls %d", answer, err, serverCalls)
	}
	terminal, err := os.ReadFile(ttyPath)
	if err != nil || !bytes.Contains(terminal, []byte(secret)) {
		t.Fatalf("terminal: %q, %v", terminal, err)
	}
	audit, err := os.ReadFile(filepath.Join(state, "carl", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"model messages":     fmt.Sprint(s.Messages),
		"tool events":        toolEvents.String(),
		"interactive output": output.String(),
		"audit":              string(audit),
	} {
		if strings.Contains(data, secret) {
			t.Fatalf("secret in %s: %s", name, data)
		}
	}
	if !strings.Contains(string(audit), "administrative command completed; exit_status=0") || !strings.Contains(toolEvents.String(), "exit_status=0") {
		t.Fatalf("missing fixed outcome: %s %s", audit, toolEvents.String())
	}
	for _, name := range []string{"events.jsonl", "turns.jsonl"} {
		b, err := os.ReadFile(filepath.Join(state, "carl", name))
		if err != nil || bytes.Contains(b, []byte(secret)) {
			t.Fatalf("%s: %q, %v", name, b, err)
		}
	}
}

func TestHarnessAdminCancellationStopsChild(t *testing.T) {
	dir := t.TempDir()
	sudoPath := filepath.Join(dir, "fake-sudo")
	pidPath := filepath.Join(dir, "child.pid")
	if err := os.WriteFile(sudoPath, []byte("#!/bin/sh\nprintf '%s' \"$$\" > '"+pidPath+"'\nexec sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	s := harnessSession{Cwd: dir, Interactive: true,
		AdminOpenTTY: func() (*os.File, error) {
			return os.OpenFile(filepath.Join(dir, "terminal"), os.O_CREATE|os.O_RDWR, 0600)
		},
		AdminSudoPath: sudoPath,
		AdminConfirm:  func(context.Context, *os.File, string) bool { return true },
	}
	for _, tc := range []struct {
		name string
		ctx  func() (context.Context, context.CancelFunc)
		want string
	}{
		{"deadline", func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 500*time.Millisecond)
		}, "error: administrative command timed out"},
		{"cancel", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			go func() { time.Sleep(500 * time.Millisecond); cancel() }()
			return ctx, cancel
		}, "error: administrative command cancelled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = os.Remove(pidPath)
			ctx, cancel := tc.ctx()
			defer cancel()
			start := time.Now()
			if got := harnessTestCall(&s, ctx, "request_admin_command", map[string]string{"command": "sleep"}); got != tc.want || time.Since(start) > 3*time.Second {
				t.Fatalf("cancellation: %q after %s", got, time.Since(start))
			}
			b, err := os.ReadFile(pidPath)
			var pid int
			if err != nil || strings.TrimSpace(string(b)) == "" {
				t.Fatalf("fake sudo never started: %q, %v", b, err)
			}
			if _, err := fmt.Sscan(string(b), &pid); err != nil || pid <= 0 {
				t.Fatalf("fake sudo pid: %q, %v", b, err)
			}
			if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Fatalf("fake sudo remained after cancellation: pid %d, %v", pid, err)
			}
		})
	}
}

func TestHarnessJobReadOnly(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	s := harnessSession{Cwd: t.TempDir(), Role: "coder", JobID: "job", Write: false}
	for _, name := range []string{"write_file", "run_command"} {
		c := harnessCall{}
		c.Function.Name = name
		c.Function.Arguments = json.RawMessage(`{"path":"a","content":"x","command":"pwd"}`)
		if got := s.tool(context.Background(), c); !strings.Contains(got, "denied") {
			t.Fatal(got)
		}
	}
}

func TestHarnessFileToolsExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, "note"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	s := harnessSession{Cwd: t.TempDir(), Write: true, Yes: true}
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		args map[string]string
		want string
	}{
		{"read_file", map[string]string{"path": "~/note"}, "hello"},
		{"list_files", map[string]string{"path": "~"}, "note"},
		{"grep", map[string]string{"path": "~/", "pattern": "hello"}, "note:1:hello"},
		{"search", map[string]string{"path": "~/", "pattern": "hello"}, "note:1:hello"},
		{"write_file", map[string]string{"path": "~/new", "content": "new"}, "ok"},
		{"edit_file", map[string]string{"path": "~/new", "old": "new", "new": "edited"}, "ok"},
	} {
		if got := harnessTestCall(&s, ctx, tc.name, tc.args); !strings.Contains(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(home, "new")); err != nil || string(b) != "edited" {
		t.Fatalf("home write: %q, %v", b, err)
	}
}

func TestHarnessModelListing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, `{"models":[{"name":"a"},{"name":"b"}]}`)
		case "/api/ps":
			fmt.Fprint(w, `{"models":[{"name":"b"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fakeOllama(t, server.Client().Transport.RoundTrip)
	all, loaded, err := harnessModels(context.Background(), server.URL)
	if err != nil || len(all) != 2 || !loaded["b"] || loaded["a"] {
		t.Fatalf("%v %v %v", all, loaded, err)
	}
}

func TestHarnessIterationCap(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			fmt.Fprint(w, `{}`)
			return
		}
		var body struct {
			Tools []any `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Tools) == 0 {
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":"Here is what I know."},"done":true}`)
			return
		}
		fmt.Fprintln(w, `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"list_files","arguments":{"path":"."}}}]},"done":true}`)
	}))
	defer server.Close()
	fakeOllama(t, server.Client().Transport.RoundTrip)
	s := harnessSession{Model: "m", Cwd: dir, Role: "epm"}
	got, err := s.turn(context.Background(), "loop", server.URL)
	if err != nil || got != "Here is what I know." {
		t.Fatal(got, err)
	}
}

func TestHarnessJobResult(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", dir)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			fmt.Fprint(w, `{}`)
			return
		}
		fmt.Fprintln(w, `{"message":{"role":"assistant","content":"report: v2"},"done":true,"prompt_eval_count":5,"eval_count":2}`)
	}))
	defer server.Close()
	fakeOllama(t, server.Client().Transport.RoundTrip)
	t.Setenv("OLLAMA_HOST", server.URL)
	jobDir := filepath.Join(dir, "jobs", "test-local")
	if err := os.MkdirAll(jobDir, 0700); err != nil {
		t.Fatal(err)
	}
	j := Job{ID: "test-local", Agent: "ollama", Role: "epm", Model: "m", Cwd: dir, Sandbox: "read-only", TimeLimit: "1m", EventsPath: filepath.Join(jobDir, "events.jsonl"), StderrPath: filepath.Join(jobDir, "stderr.log"), ResultPath: filepath.Join(jobDir, "result.txt")}
	if err := writeJob(j); err != nil {
		t.Fatal(err)
	}
	var events, stderr bytes.Buffer
	if err := runOllamaJob(&j, []byte("work"), &events, &stderr); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(j.ResultPath)
	if err != nil || string(b) != "report: v2" || j.Status != "completed" || j.Usage.Input != 5 {
		t.Fatalf("%q %v %+v", b, err, j)
	}
}

func TestHarnessTaskV1ToolGates(t *testing.T) {
	state, dir := t.TempDir(), t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	task := parseTaskSignals([]byte("task: v1\nowns: [docs/report.md]\navoid: [commands]\nchecks: [review]\ndetail: /tmp/task.md\n"))
	s := harnessSession{Cwd: dir, Role: "epm", JobID: "task-job", Write: true, Task: &task}
	call := func(name string, args map[string]string) string {
		b, _ := json.Marshal(args)
		c := harnessCall{}
		c.Function.Name, c.Function.Arguments = name, b
		return s.tool(context.Background(), c)
	}
	marker := filepath.Join(dir, "ran")
	if got := call("run_command", map[string]string{"command": "touch " + marker}); got != "error: run_command forbidden by task v1 avoid" {
		t.Fatal(got)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("forbidden command ran: %v", err)
	}
	if got := call("write_file", map[string]string{"path": "docs/report.md", "content": "one"}); got != "ok" {
		t.Fatal(got)
	}
	for _, path := range []string{"docs/other.md", "../outside.md", "docs/../outside.md"} {
		if got := call("write_file", map[string]string{"path": path, "content": "bad"}); got != "error: document path outside task v1 owns" {
			t.Fatalf("%s: %s", path, got)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "docs", "report.md"), filepath.Join(dir, "alias.md")); err != nil {
		t.Fatal(err)
	}
	if got := call("edit_file", map[string]string{"path": "alias.md", "old": "one", "new": "two"}); got != "ok" {
		t.Fatal(got)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "docs", "escape")); err != nil {
		t.Fatal(err)
	}
	if got := call("write_file", map[string]string{"path": "docs/escape/report.md", "content": "bad"}); got != "error: document path outside task v1 owns" {
		t.Fatal(got)
	}
	if got := call("run_command", map[string]string{"command": "pwd"}); got != "error: run_command forbidden by task v1 avoid" {
		t.Fatal(got)
	}
	task.Avoid = []string{"run_command"}
	if got := call("run_command", map[string]string{"command": "pwd"}); got != "error: run_command forbidden by task v1 avoid" {
		t.Fatal(got)
	}
	task.Avoid = []string{"tests"}
	if got := call("run_command", map[string]string{"command": "pwd"}); strings.TrimSpace(got) != dir {
		t.Fatal(got)
	}
	audit, err := harnessAuditPath()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(audit)
	if err != nil {
		t.Fatal(err)
	}
	var entry map[string]any
	if err := json.Unmarshal(bytes.Split(b, []byte{'\n'})[0], &entry); err != nil || entry["tool"] != "run_command" || entry["outcome"] != "error: run_command forbidden by task v1 avoid" {
		t.Fatalf("attempt missing from audit: %v %v", entry, err)
	}
	task.Owns = []string{"docs/*.md"}
	if got := call("write_file", map[string]string{"path": "docs/report.md", "content": "bad"}); got != "error: document path outside task v1 owns" {
		t.Fatal(got)
	}
	task.Owns = []string{"docs/dangling.md"}
	if err := os.Symlink(filepath.Join(t.TempDir(), "outside.md"), filepath.Join(dir, "docs", "dangling.md")); err != nil {
		t.Fatal(err)
	}
	if got := call("write_file", map[string]string{"path": "docs/dangling.md", "content": "bad"}); got != "error: document path outside task v1 owns" {
		t.Fatal(got)
	}
}

func TestHarnessTaskToolSchema(t *testing.T) {
	for _, tc := range []struct {
		name, role, jobID string
		avoid             []string
		forbidden         bool
	}{
		{"commands", "epm", "task-job", []string{"commands"}, true},
		{"run_command", "epm", "task-job", []string{"run_command"}, true},
		{"prose is not a gate", "epm", "task-job", []string{"please avoid commands"}, false},
		{"coder", "coder", "task-job", []string{"commands"}, false},
		{"interactive", "epm", "", []string{"commands"}, false},
		{"non-task", "epm", "task-job", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
			var task *taskSignals
			if tc.avoid != nil {
				task = &taskSignals{Avoid: tc.avoid}
			}
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/show" {
					fmt.Fprint(w, `{}`)
					return
				}
				var body struct {
					Messages []harnessMessage `json:"messages"`
					Tools    []struct {
						Function struct {
							Name string `json:"name"`
						} `json:"function"`
					} `json:"tools"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				found := map[string]bool{}
				for _, tool := range body.Tools {
					found[tool.Function.Name] = true
				}
				coderJob := tc.role == "coder" && tc.jobID != ""
				if found["run_command"] == tc.forbidden || !found["read_file"] || found["spawn_agent"] == coderJob || found["request_admin_command"] == (tc.jobID != "") {
					t.Errorf("unexpected tools: %v", found)
				}
				for _, name := range []string{"list_jobs", "wait_job", "read_job"} {
					if found[name] == coderJob {
						t.Errorf("unexpected %s schema: %v", name, found)
					}
				}
				if len(body.Messages) == 0 || body.Messages[0].Role != "system" {
					t.Errorf("missing system message: %+v", body.Messages)
				} else if coderJob {
					system := body.Messages[0].Content
					for _, want := range []string{"assigned coding worker", "assigned worktree", "owned paths", "requested checks", "report: v2"} {
						if !strings.Contains(system, want) {
							t.Errorf("coder system missing %q: %s", want, system)
						}
					}
					if strings.Contains(system, "serve as an EPM") || strings.Contains(system, "EPMs delegate all code") {
						t.Errorf("coder received EPM instructions: %s", system)
					}
				} else if !strings.Contains(body.Messages[0].Content, "serve as an EPM") {
					t.Errorf("EPM system missing: %s", body.Messages[0].Content)
				}
				requests++
				if tc.forbidden && requests == 1 {
					fmt.Fprintln(w, `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"run_command","arguments":{"command":"touch forbidden-marker"}}}]},"done":true}`)
					return
				}
				fmt.Fprintln(w, `{"message":{"role":"assistant","content":"report: v2\nstatus: done\nsummary: Complete.\nchecks: none\ndetail: /tmp/report.md"},"done":true}`)
			}))
			defer server.Close()
			fakeOllama(t, server.Client().Transport.RoundTrip)
			dir := t.TempDir()
			s := harnessSession{Model: "m", Cwd: dir, Role: tc.role, JobID: tc.jobID, Task: task, Write: true}
			answer, err := s.turn(context.Background(), "task", server.URL)
			if err != nil || !strings.HasPrefix(answer, "report: v2") {
				t.Fatalf("turn: %q, %v", answer, err)
			}
			wantRequests := 1
			if tc.forbidden {
				wantRequests = 2
			}
			if requests != wantRequests {
				t.Fatalf("requests: %d", requests)
			}
			if _, err := os.Stat(filepath.Join(dir, "forbidden-marker")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("forbidden command ran: %v", err)
			}
		})
	}
}

func TestHarnessCoderRejectsDelegationCalls(t *testing.T) {
	state, dir := t.TempDir(), t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	spool := filepath.Join(dir, "spool")
	s := harnessSession{Cwd: dir, Role: "coder", JobID: "coder-job", Write: true, SpoolDir: spool}
	for _, name := range []string{"spawn_agent", "list_jobs", "wait_job", "read_job"} {
		t.Run(name, func(t *testing.T) {
			got := harnessTestCall(&s, context.Background(), name, map[string]string{"id": "other-job"})
			if got != "error: delegation tools unavailable to coder jobs" {
				t.Fatal(got)
			}
		})
	}
	if _, err := os.Stat(spool); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("delegation created spool: %v", err)
	}
	epm := harnessSession{Cwd: dir, Role: "epm", JobID: "epm-job"}
	if got := harnessTestCall(&epm, context.Background(), "read_job", map[string]string{"id": "missing"}); got == "error: delegation tools unavailable to coder jobs" {
		t.Fatal("EPM job delegation was blocked")
	}
}

func TestHarnessReportValidation(t *testing.T) {
	dir := t.TempDir()
	detail := filepath.Join(dir, "docs", "report.md")
	if err := os.Mkdir(filepath.Dir(detail), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(detail, []byte("details"), 0600); err != nil {
		t.Fatal(err)
	}
	valid := "report: v2\nstatus: done\nsummary: Wrote the report.\nchecks: pass\ndetail: " + detail
	for _, tc := range []struct {
		name, report string
		valid        bool
	}{
		{"valid", valid, true},
		{"fenced", "```yaml\n" + valid + "\n```", false},
		{"missing", "report: v2\nstatus: done", false},
		{"duplicate", valid + "\nstatus: done", false},
		{"bad status", strings.Replace(valid, "status: done", "status: success", 1), false},
		{"outside detail", strings.Replace(valid, detail, filepath.Join(t.TempDir(), "report.md"), 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateHarnessReport(tc.report, dir, true)
			if (err == nil) != tc.valid {
				t.Fatalf("validation: %v", err)
			}
		})
	}
}

func TestHarnessTaskV1JobResultGate(t *testing.T) {
	for _, tc := range []struct {
		name, first, second, result, want string
		requests                          int
		secondCall                        bool
	}{
		{"invalid then invalid", "Plain prose", "Still prose", "Still prose", "failed", 2, false},
		{"invalid then valid", "Plain prose", "report: v2\nstatus: done\nsummary: Wrote the report.\nchecks: pass\ndetail: DETAIL", "report: v2\nstatus: done\nsummary: Wrote the report.\nchecks: pass\ndetail: DETAIL", "completed", 2, false},
		{"repair ignores emitted tool", "Plain prose", "report: v2\nstatus: done\nsummary: Wrote the report.\nchecks: pass\ndetail: DETAIL", "report: v2\nstatus: done\nsummary: Wrote the report.\nchecks: pass\ndetail: DETAIL", "completed", 2, true},
		{"valid first", "report: v2\nstatus: done\nsummary: Wrote the report.\nchecks: pass\ndetail: DETAIL", "", "report: v2\nstatus: done\nsummary: Wrote the report.\nchecks: pass\ndetail: DETAIL", "completed", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, dir := t.TempDir(), t.TempDir()
			t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
			detail := filepath.Join(dir, "docs", "report.md")
			if err := os.Mkdir(filepath.Dir(detail), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(detail, []byte("details"), 0600); err != nil {
				t.Fatal(err)
			}
			result := strings.ReplaceAll(tc.result, "DETAIL", detail)
			var requests int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/show" {
					fmt.Fprint(w, `{}`)
					return
				}
				var request struct {
					Tools    []any            `json:"tools"`
					Messages []harnessMessage `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				requests++
				answer := strings.ReplaceAll(tc.first, "DETAIL", detail)
				if requests == 2 {
					if len(request.Tools) != 0 || !strings.Contains(request.Messages[len(request.Messages)-1].Content, "Correct only the final response format") {
						t.Errorf("repair request has tools or missing reminder: %+v", request)
					}
					answer = strings.ReplaceAll(tc.second, "DETAIL", detail)
				}
				message := map[string]any{"role": "assistant", "content": answer}
				if tc.secondCall && requests == 2 {
					message["tool_calls"] = []any{map[string]any{"function": map[string]any{"name": "write_file", "arguments": map[string]string{"path": detail, "content": "changed"}}}}
				}
				b, _ := json.Marshal(map[string]any{"message": message, "done": true, "prompt_eval_count": 3, "eval_count": 2})
				fmt.Fprintln(w, string(b))
			}))
			defer server.Close()
			fakeOllama(t, server.Client().Transport.RoundTrip)
			t.Setenv("OLLAMA_HOST", server.URL)
			jobDir := filepath.Join(state, "jobs", "task-job")
			if err := os.MkdirAll(jobDir, 0700); err != nil {
				t.Fatal(err)
			}
			j := Job{ID: "task-job", Agent: "carl", Role: "epm", Model: "m", Cwd: dir, Sandbox: "workspace-write", TimeLimit: "1m", ResultPath: filepath.Join(jobDir, "result.txt")}
			if err := writeJob(j); err != nil {
				t.Fatal(err)
			}
			prompt := []byte("task: v1\ngoal: Write report\nowns: [docs/report.md]\nchecks: [review]\ndetail: /tmp/task.md\n")
			if err := runOllamaJob(&j, prompt, io.Discard, io.Discard); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(j.ResultPath)
			if err != nil || string(b) != result || j.Status != tc.want || requests != tc.requests || j.Usage.Input != int64(3*requests) {
				t.Fatalf("raw result %q, err %v, status %s, problem %s", b, err, j.Status, j.Error)
			}
			written, err := os.ReadFile(detail)
			if err != nil || string(written) != "details" {
				t.Fatalf("repair executed tool: %q, %v", written, err)
			}
			events, err := os.ReadFile(filepath.Join(state, "carl", "events.jsonl"))
			if err != nil || strings.Count(string(events), `"event":"report_repair"`) != tc.requests-1 {
				t.Fatalf("repair events: %s, %v", events, err)
			}
			if tc.want == "failed" && !strings.Contains(j.Error, "invalid report v2") {
				t.Fatal(j.Error)
			}
			perf, err := buildCarlPerf(20, "")
			if err != nil || perf.Sources["events"].SkippedLines != 0 || perf.Aggregate.ReportRepairs != tc.requests-1 || perf.Aggregate.ModelRequests != tc.requests {
				t.Fatalf("perf from emitted events: %+v, %v", perf, err)
			}
		})
	}
}

func TestHarnessReportRepairLimits(t *testing.T) {
	for _, tc := range []struct {
		name, first, status, problem string
		requests                     int
	}{
		// The second reply would pass the gate by downgrading status.
		{"missing detail is not repaired", "report: v2\nstatus: done\nsummary: Wrote the report.\nchecks: pass\ndetail: DETAIL", "failed", "detail file does not exist", 1},
		{"failed repair request keeps first response", "Plain prose", "failed", "Ollama HTTP 500", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, dir := t.TempDir(), t.TempDir()
			t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
			first := strings.ReplaceAll(tc.first, "DETAIL", filepath.Join(dir, "docs", "report.md"))
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/show" {
					fmt.Fprint(w, `{}`)
					return
				}
				requests++
				content := first
				if requests > 1 {
					if tc.name == "failed repair request keeps first response" {
						http.Error(w, "unavailable", http.StatusInternalServerError)
						return
					}
					content = "report: v2\nstatus: partial\nsummary: Downgraded.\nchecks: none\ndetail: /tmp/report.md"
				}
				b, _ := json.Marshal(map[string]any{"message": map[string]any{"role": "assistant", "content": content}, "done": true})
				fmt.Fprintln(w, string(b))
			}))
			defer server.Close()
			fakeOllama(t, server.Client().Transport.RoundTrip)
			t.Setenv("OLLAMA_HOST", server.URL)
			jobDir := filepath.Join(state, "jobs", "task-job")
			if err := os.MkdirAll(jobDir, 0700); err != nil {
				t.Fatal(err)
			}
			j := Job{ID: "task-job", Agent: "carl", Role: "epm", Model: "m", Cwd: dir, Sandbox: "workspace-write", TimeLimit: "1m", ResultPath: filepath.Join(jobDir, "result.txt")}
			if err := writeJob(j); err != nil {
				t.Fatal(err)
			}
			prompt := []byte("task: v1\ngoal: Write report\nowns: [docs/report.md]\nchecks: [review]\ndetail: /tmp/task.md\n")
			if err := runOllamaJob(&j, prompt, io.Discard, io.Discard); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(j.ResultPath)
			if err != nil || string(b) != first || j.Status != tc.status || !strings.Contains(j.Error, tc.problem) || requests != tc.requests {
				t.Fatalf("raw result %q, err %v, requests %d, status %s, problem %s", b, err, requests, j.Status, j.Error)
			}
		})
	}
}

func TestHarnessRangesAliasAndErrors(t *testing.T) {
	dir := t.TempDir()
	s := harnessSession{Cwd: dir}
	var lines strings.Builder
	for i := 1; i <= 20000; i++ {
		fmt.Fprintf(&lines, "line %d\n", i)
	}
	if err := os.WriteFile(filepath.Join(dir, "lines.txt"), []byte(lines.String()), 0600); err != nil {
		t.Fatal(err)
	}
	got := harnessTestCall(&s, context.Background(), "read_file", map[string]string{"path": "lines.txt", "line_start": "199", "line_end": "200"})
	if got != "line 199\nline 200" {
		t.Fatal(got)
	}
	numeric := harnessCall{}
	numeric.Function.Name = "read_file"
	numeric.Function.Arguments = json.RawMessage(`{"path":"lines.txt","line_start":199,"line_end":200}`)
	if got := s.executeTool(context.Background(), numeric); got != "line 199\nline 200" {
		t.Fatal(got)
	}
	if got = harnessTestCall(&s, context.Background(), "search", map[string]string{"path": dir, "pattern": "line 199"}); !strings.Contains(got, "lines.txt:199:line 199") {
		t.Fatal(got)
	}
	if got = harnessTestCall(&s, context.Background(), "read_file", map[string]string{"path": "lines.txt"}); !strings.Contains(got, "truncated:") || !strings.Contains(got, "total lines") || !strings.Contains(got, "line_start=") {
		t.Fatal(got)
	}
	call := harnessCall{}
	call.Function.Name = "missing"
	call.Function.Arguments = json.RawMessage(`{}`)
	if got = s.executeTool(context.Background(), call); !strings.Contains(got, "valid tools:") || !strings.Contains(got, "read_file") {
		t.Fatal(got)
	}
	call.Function.Name = "read_file"
	call.Function.Arguments = json.RawMessage(`{"path":"x","bogus":1}`)
	if got = s.executeTool(context.Background(), call); !strings.Contains(got, "accepted fields:") || !strings.Contains(got, "line_start") {
		t.Fatal(got)
	}
}

func harnessResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func testHandoffRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "20-context"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"README.md": "private-marker-overview", filepath.Join("20-context", "handoff-notes.md"): "private-marker-notes"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestHarnessHandoffContext(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	root := testHandoffRoot(t)
	requests := 0
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/show" {
			return harnessResponse(`{"model_info":{"test.context_length":8192}}`), nil
		}
		requests++
		var body struct {
			Messages []harnessMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(body.Messages[0].Content, "private-marker-overview") || !strings.Contains(body.Messages[0].Content, "private-marker-notes") {
			t.Fatal("interactive system context missing fixture files")
		}
		return harnessResponse(`{"message":{"role":"assistant","content":"OK"},"done":true}`), nil
	})
	var warnings bytes.Buffer
	s := harnessSession{Model: "m", Cwd: t.TempDir(), Role: "epm", Interactive: true, HandoffRoot: root, Warnings: &warnings}
	if _, err := s.turn(context.Background(), "first", "http://ollama.test"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "README.md")); err != nil {
		t.Fatal(err)
	}
	s.Messages = nil // /clear starts a new conversation within the same process.
	if _, err := s.turn(context.Background(), "second", "http://ollama.test"); err != nil {
		t.Fatal(err)
	}
	if requests != 2 || warnings.Len() != 0 {
		t.Fatal(requests, warnings.String())
	}
	for _, name := range []string{"audit.jsonl", "events.jsonl", "turns.jsonl"} {
		b, err := os.ReadFile(filepath.Join(os.Getenv("AGENT_BRIDGE_STATE_DIR"), "carl", name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "private-marker") {
			t.Fatalf("fixture context leaked to %s", name)
		}
	}
}

func TestHarnessHandoffExclusionsAndLimits(t *testing.T) {
	root := testHandoffRoot(t)
	for _, tc := range []struct {
		name string
		edit func(*harnessSession)
	}{
		{"job", func(s *harnessSession) { s.JobID = "job-1" }},
		{"prompt-file", func(s *harnessSession) { s.PromptFile = true }},
		{"non-interactive", func(s *harnessSession) { s.Interactive = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := harnessSession{Interactive: true, HandoffRoot: root}
			tc.edit(&s)
			if got := s.handoffContext(); got != "" || s.HandoffLoaded {
				t.Fatal("excluded session loaded context")
			}
		})
	}
	if got, err := readHarnessHandoff(filepath.Join(t.TempDir(), "missing")); err != nil || got != "" {
		t.Fatal(got, err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(strings.Repeat("x", harnessHandoffLimit+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := readHarnessHandoff(root); err == nil || got != "" {
		t.Fatal("oversize file accepted")
	}
	if err := os.Remove(filepath.Join(root, "README.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "20-context", "handoff-notes.md"), filepath.Join(root, "README.md")); err != nil {
		t.Fatal(err)
	}
	if got, err := readHarnessHandoff(root); err == nil || got != "" {
		t.Fatal("symlink accepted")
	}
	if err := os.Remove(filepath.Join(root, "README.md")); err != nil {
		t.Fatal(err)
	}
	var warnings bytes.Buffer
	s := harnessSession{Interactive: true, HandoffRoot: root, Warnings: &warnings}
	if got := s.handoffContext(); got != "" || !strings.Contains(warnings.String(), "personal context unavailable") || strings.Contains(warnings.String(), root) {
		t.Fatal("missing file did not produce content-free status")
	}
}

func TestHarnessLoopGuardAndContext(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "note"), []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	requests := 0
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/show" {
			return harnessResponse(`{"model_info":{"test.context_length":8192}}`), nil
		}
		requests++
		var body struct {
			Tools   []any `json:"tools"`
			Options struct {
				NumCtx int `json:"num_ctx"`
			} `json:"options"`
			Messages []harnessMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Options.NumCtx != 8192 {
			t.Fatalf("num_ctx %d", body.Options.NumCtx)
		}
		if requests == 3 && !strings.Contains(body.Messages[len(body.Messages)-1].Content, "identical") {
			t.Fatal(body.Messages)
		}
		if requests == 4 {
			if len(body.Tools) != 0 {
				t.Fatal("loop guard sent tools")
			}
			return harnessResponse(`{"message":{"role":"assistant","content":"Known answer"},"done":true}`), nil
		}
		return harnessResponse(`{"message":{"role":"assistant","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"note"}}}]},"done":true}`), nil
	})
	s := harnessSession{Model: "m", Cwd: dir}
	got, err := s.turn(context.Background(), "what am I working on?", "http://ollama.test")
	if err != nil || got != "Known answer" || requests != 4 {
		t.Fatal(got, err, requests)
	}
	if !strings.Contains(s.Messages[0].Content, "Recent projects") {
		t.Fatal(s.Messages[0])
	}
}

func TestHarnessContextCapsAndSwitch(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	var requested []int
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/show" {
			var body struct {
				Model string `json:"model"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.Model == "small" {
				return harnessResponse(`{"model_info":{"x.context_length":8192}}`), nil
			}
			return harnessResponse(`{"model_info":{"x.context_length":131072}}`), nil
		}
		var body struct {
			Options struct {
				NumCtx int `json:"num_ctx"`
			} `json:"options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		requested = append(requested, body.Options.NumCtx)
		return harnessResponse(`{"message":{"role":"assistant","content":"ok"},"done":true}`), nil
	})
	s := harnessSession{Model: "large", Cwd: t.TempDir()}
	turn := func() {
		t.Helper()
		if _, err := s.turn(context.Background(), "hello", "http://ollama.test"); err != nil {
			t.Fatal(err)
		}
	}
	turn()
	if err := s.setContext("65536"); err != nil {
		t.Fatal(err)
	}
	turn()
	s.Model, s.ContextLimit = "small", 0 // /model retains the override and clears the cache
	turn()
	if err := s.setContext("auto"); err != nil {
		t.Fatal(err)
	}
	turn()
	s.Model, s.ContextLimit = "large", 0
	turn()
	want := []int{32768, 65536, 8192, 8192, 32768}
	if fmt.Sprint(requested) != fmt.Sprint(want) {
		t.Fatalf("num_ctx = %v, want %v", requested, want)
	}
}

func TestHarnessContextLimitValidation(t *testing.T) {
	for _, value := range []string{"", "auto", "0", "1023", "262145", "1.5", "-2048", " 2048"} {
		if _, err := parseHarnessContextLimit(value); err == nil {
			t.Errorf("accepted %q", value)
		}
		if err := localHarnessCommandNamed("carl", []string{"--context-limit", value}); err == nil || !strings.Contains(err.Error(), "context limit") {
			t.Errorf("CLI %q: %v", value, err)
		}
	}
	s := harnessSession{ContextOverride: 4096, ContextLimit: 4096}
	if err := s.setContext("invalid"); err == nil || s.ContextOverride != 4096 || s.ContextLimit != 4096 {
		t.Fatalf("invalid command mutated cap: override=%d effective=%d, %v", s.ContextOverride, s.ContextLimit, err)
	}
	if err := s.setContext("auto"); err != nil || s.ContextOverride != 0 || s.ContextLimit != 0 {
		t.Fatalf("auto command: override=%d effective=%d, %v", s.ContextOverride, s.ContextLimit, err)
	}
}

func TestHarnessEmptyAndThinkingOnly(t *testing.T) {
	for _, thinking := range []string{"", "planning quietly"} {
		t.Run(thinking, func(t *testing.T) {
			t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
			s := harnessSession{Model: "m", Cwd: t.TempDir(), ContextLimit: harnessContextLimit}
			requests := 0
			fakeOllama(t, func(r *http.Request) (*http.Response, error) {
				requests++
				var body struct {
					Tools []any `json:"tools"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				if requests == 2 && len(body.Tools) != 0 {
					t.Fatal("retry sent tools")
				}
				b, _ := json.Marshal(map[string]any{"message": map[string]string{"role": "assistant", "thinking": thinking}, "done": true})
				return harnessResponse(string(b)), nil
			})
			got, err := s.turn(context.Background(), "hello", "http://ollama.test")
			if err != nil || requests != 2 || !strings.Contains(got, "couldn't produce an answer") {
				t.Fatal(got, err, requests)
			}
			if thinking != "" && !strings.Contains(got, thinking) {
				t.Fatal(got)
			}
		})
	}
}

func TestHarnessEmptyRetryAnswers(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	s := harnessSession{Model: "m", Cwd: t.TempDir(), ContextLimit: harnessContextLimit}
	requests := 0
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		requests++
		var body struct {
			Tools []any `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if requests == 1 {
			return harnessResponse(`{"message":{"role":"assistant","thinking":"thinking"},"done":true}`), nil
		}
		if len(body.Tools) != 0 {
			t.Fatal("retry sent tools")
		}
		return harnessResponse(`{"message":{"role":"assistant","content":"Answer after retry"},"done":true}`), nil
	})
	got, err := s.turn(context.Background(), "hello", "http://ollama.test")
	if err != nil || got != "Answer after retry" || requests != 2 {
		t.Fatal(got, err, requests)
	}
}

func TestHarnessCompactionKeepsUserAndSystem(t *testing.T) {
	s := harnessSession{Messages: []harnessMessage{{Role: "system", Content: "rules"}, {Role: "user", Content: "question"}, {Role: "tool", Content: strings.Repeat("result", 4000)}}}
	var err error
	s.Messages, _, err = compactHarnessRequest(s.Messages, nil, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if s.Messages[0].Content != "rules" || s.Messages[1].Content != "question" || !strings.Contains(s.Messages[2].Content, "omitted") {
		t.Fatal(s.Messages)
	}
}

func TestCarlEntryAuthentication(t *testing.T) {
	denial := errors.New("native authentication denied")
	for _, name := range []string{"carl", "agent-bridge local"} {
		for _, args := range [][]string{nil, {"--model", "fixture"}, {"--yes"}, {"--prompt-file", "/missing"}} {
			calls := 0
			err := runLocalHarness(name, args, func() error { calls++; return denial })
			if calls != 1 || !errors.Is(err, denial) {
				t.Fatalf("%s %v calls=%d error=%v", name, args, calls, err)
			}
		}
	}
}

func TestCarlEntryTurns(t *testing.T) {
	for _, worker := range []bool{true, false} {
		t.Run(fmt.Sprintf("worker_%t", worker), func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
			profiles := filepath.Join(dir, "profiles")
			if err := os.WriteFile(profiles, []byte("profiles:\n  ollama-std:\n    agent: carl\n    model: fixture\n    effort: medium\n    time_limit: 20m\n"), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("AGENT_BRIDGE_PROFILES", profiles)
			prompt := filepath.Join(dir, "task")
			if err := os.WriteFile(prompt, []byte("A simple task"), 0600); err != nil {
				t.Fatal(err)
			}
			authenticated := false
			turns := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !worker && !authenticated {
					t.Error("request before authentication")
				}
				switch r.URL.Path {
				case "/api/tags", "/api/ps":
					fmt.Fprint(w, `{"models":[{"name":"fixture"}]}`)
				case "/api/show":
					fmt.Fprint(w, `{}`)
				case "/api/chat":
					var request struct {
						Model    string
						Messages []harnessMessage
						Tools    []json.RawMessage
						Options  map[string]int
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Error(err)
						return
					}
					turns++
					if worker {
						if request.Model != "fixture" || len(request.Tools) != 0 || request.Options["num_ctx"] != harnessContextLimit || !strings.Contains(request.Messages[0].Content, "Current role: coder") {
							t.Error("incorrect worker request")
						}
					} else if turns == 1 {
						fmt.Fprintln(w, `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"write_file","arguments":{"path":"marker","content":"ok"}}},{"function":{"name":"run_command","arguments":{"command":"cat marker"}}}]},"done":true}`)
						return
					} else if request.Messages[len(request.Messages)-1].Content != "ok" {
						t.Error("ordinary command or file write failed")
					}
					fmt.Fprintln(w, `{"message":{"role":"assistant","content":"answer"},"done":true}`)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
			}))
			defer server.Close()
			fakeOllama(t, server.Client().Transport.RoundTrip)
			t.Setenv("OLLAMA_HOST", server.URL)
			args := []string{"--prompt-file", prompt, "--cwd", dir}
			if worker {
				if err := runAs("carl", append(args, "-worker")); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := runLocalHarness("carl", append(args, "--model", "fixture"), func() error { authenticated = true; return nil }); err != nil {
					t.Fatal(err)
				}
			}
			if turns == 0 {
				t.Fatal("missing model response")
			}
		})
	}
}

func TestCarlAuthenticationPolicy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		outcomes []string
		success  bool
	}{
		{"passwordless", []string{"/usr/bin/true"}, false},
		{"denied", []string{"/usr/bin/false", "/usr/bin/false"}, false},
		{"authenticated", []string{"/usr/bin/false", "/usr/bin/true"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cmds []*exec.Cmd
			tty, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer tty.Close()
			err = authenticateCarlTTY(tty, func(path string, args ...string) *exec.Cmd {
				i := len(cmds)
				want := "-k -- /usr/bin/true"
				if i == 0 {
					want = "-n " + want
				}
				if i >= len(tc.outcomes) || path != "/usr/bin/sudo" || strings.Join(args, " ") != want {
					t.Fatalf("unexpected invocation %s %v", path, args)
				}
				cmd := exec.Command(tc.outcomes[i])
				cmds = append(cmds, cmd)
				return cmd
			})
			if len(cmds) != len(tc.outcomes) || (err == nil) != tc.success {
				t.Fatalf("%d calls, %v", len(cmds), err)
			}
			if len(cmds) == 2 && (cmds[1].Stdin != tty || cmds[1].Stdout != tty || cmds[1].Stderr != tty) {
				t.Fatal("native prompt not attached to terminal")
			}
		})
	}
}

func TestHarnessContextBudget(t *testing.T) {
	s := harnessSession{Role: "epm", Interactive: true, HandoffLoaded: true, HandoffContext: strings.Repeat("h", 5700)}
	s.ensureHistory("hello")
	messages := attentionRequestMessages(s.Messages, strings.Repeat("a", 350))
	messages = append(messages, harnessMessage{Role: "user", Content: "hello"})
	tools := s.tools()
	schema, _ := json.Marshal(tools)
	t.Log("message estimate", harnessMessageTokens(messages), "tool bytes", len(schema))
	if _, _, err := compactHarnessRequest(messages, tools, 8192); err != nil {
		t.Fatal(err)
	}
	messages = append(messages, harnessMessage{Role: "assistant", ToolCalls: []harnessCall{{}}}, harnessMessage{Role: "tool", Content: strings.Repeat("x", 9000)}, harnessMessage{Role: "assistant", Content: "old answer"}, harnessMessage{Role: "user", Content: "latest"}, harnessMessage{Role: "system", Content: "delegate"})
	got, removed, err := compactHarnessRequest(messages, tools, 8192)
	if err != nil || removed != 4 || len(got) != 3 || got[0].Content != messages[0].Content || got[1].Content != "latest" || got[2].Content != "delegate" {
		t.Fatal(err, removed, len(got))
	}
	messages[5].Content = strings.Repeat("x", 20000)
	if _, _, err := compactHarnessRequest(messages, tools, 8192); err == nil {
		t.Fatal("oversized current prompt accepted")
	}
}

func TestShareFinalReadSpace(t *testing.T) {
	first := strings.Repeat("雪", 1117) + "ab"
	second := strings.Repeat("x", 16<<10) + "\n[tool result truncated]"
	original := []harnessMessage{{Role: "system", Content: "system"}, {Role: "user", Content: "question"}}
	for _, content := range []string{first, second, "module example"} {
		var c harnessCall
		c.Function.Name = "read_file"
		original = append(original, harnessMessage{Role: "assistant", ToolCalls: []harnessCall{c}}, harnessMessage{Role: "tool", ToolName: "read_file", Content: content})
	}
	original = append(original, harnessMessage{Role: "system", Content: "answer now"})
	for _, spare := range []int{0, 90, 600} {
		fitted := append([]harnessMessage(nil), original...)
		fitted[3].Content, fitted[5].Content = toolOmission, toolOmission
		budget := harnessMessageTokens(fitted) + spare
		fitted[5].Content = second
		trimHarnessTools(fitted, harnessMessageTokens(fitted)-budget)
		shareFinalReadSpace(original, fitted, budget)
		if harnessMessageTokens(fitted) > budget || fitted[7].Content != "module example" || original[3].Content != first || original[5].Content != second {
			t.Fatal("budget, short read or history changed", spare)
		}
		for _, i := range []int{3, 5} {
			content := fitted[i].Content
			prefix, clipped := strings.CutSuffix(content, toolOmission)
			if !clipped || !utf8.ValidString(prefix) || !strings.HasPrefix(original[i].Content, prefix) || len(prefix) < min(500, spare) {
				t.Fatal("invalid read prefix", spare, i, len(prefix))
			}
			t.Logf("%d spare tokens, read %d retained %d prefix bytes", spare, i, len(prefix))
		}
		if spare == 600 && len(fitted[5].Content) <= len(fitted[3].Content) {
			t.Fatal("newer read should receive remaining space")
		}
	}
}

func TestHarnessToolBudgetFallback(t *testing.T) {
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	const prompt = "You know anything about Verdant?"
	s := harnessSession{Model: "m", Cwd: t.TempDir(), ContextLimit: 8192, Role: "epm",
		HandoffLoaded: true, HandoffContext: strings.Repeat("h", 6600)}
	requests, reads := 0, 0
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		requests++
		var body struct {
			Tools    []any
			Messages []harnessMessage
			Options  struct {
				NumCtx int `json:"num_ctx"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		msgs := body.Messages
		if body.Options.NumCtx != 8192 || msgs[0].Content != s.Messages[0].Content || msgs[1].Content != prompt {
			t.Fatal("context or prompt changed")
		}
		if len(body.Tools) == 0 {
			if reads < 4 || harnessMessageTokens(msgs) > 8192-8192/6-64 {
				t.Fatal("premature or oversized fallback", reads, harnessMessageTokens(msgs))
			}
			last := msgs[len(msgs)-2]
			if last.Role != "tool" || last.Content != fmt.Sprintf("evidence %d ", reads) || msgs[len(msgs)-1].Role != "system" {
				t.Fatal("missing latest evidence or answer instruction")
			}
			for back := 1; back <= 2; back++ {
				m := msgs[len(msgs)-2-back]
				if m.ToolName != "read_file" || !strings.HasPrefix(m.Content, fmt.Sprintf("evidence %d ", reads-back)) || len(m.Content) < 500 || !utf8.ValidString(m.Content) {
					t.Fatalf("read %d lost its prefix (%d bytes)", reads-back, len(m.Content))
				}
			}
			return harnessResponse(`{"message":{"role":"assistant","content":"Verdant is a game","tool_calls":[{"function":{"name":"list_files","arguments":{"path":"."}}}]},"done":true}`), nil
		}
		if requests > 8 {
			t.Fatal("budget fallback never triggered")
		}
		var calls []string
		for range 3 {
			reads++
			path := fmt.Sprintf("file%d", reads)
			content := fmt.Sprintf("evidence %d ", reads)
			switch reads % 3 {
			case 1:
				content += strings.Repeat("a", 3353-len(content))
			case 2:
				content += strings.Repeat("x", 21274-len(content))
			}
			if err := os.WriteFile(filepath.Join(s.Cwd, path), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			calls = append(calls, fmt.Sprintf(`{"function":{"name":"read_file","arguments":{"path":%q}}}`, path))
		}
		return harnessResponse(fmt.Sprintf(`{"message":{"role":"assistant","content":%q,"tool_calls":[%s]},"done":true}`, strings.Repeat("checking ", 52), strings.Join(calls, ","))), nil
	})
	got, err := s.turn(context.Background(), prompt, "http://ollama.test")
	if err != nil || got != "Verdant is a game" || len(s.Messages[len(s.Messages)-1].ToolCalls) != 0 {
		t.Fatal(got, err, requests)
	}
	events, _ := readHarnessEvents(t, state)
	guards, executions := 0, 0
	for _, e := range events {
		if e.Event == "loop_guard" && e.ErrorCategory == "context_budget" {
			guards++
		}
		if e.Event == "tool_start" {
			executions++
		}
	}
	if guards != 1 || executions != reads {
		t.Fatal(guards, executions, reads)
	}
}

func TestHarnessRejectsTruncatedCalls(t *testing.T) {
	for _, end := range []string{`"done":true,"done_reason":"length"`, `"done":true,"prompt_eval_count":8176,"eval_count":16`, `"done":false`} {
		t.Run(end, func(t *testing.T) {
			state := t.TempDir()
			t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
			s := harnessSession{Model: "m", JobID: "truncation", Cwd: t.TempDir(), ContextLimit: 8192}
			fakeOllama(t, func(r *http.Request) (*http.Response, error) {
				return harnessResponse(`{"message":{"role":"assistant","content":"partial","tool_calls":[{"function":{"name":"list_files","arguments":{"path":"."}}}]},` + end + `}`), nil
			})
			answer, err := s.turn(context.Background(), "hello", "http://ollama.test")
			if err == nil || !strings.Contains(err.Error(), "truncated") || answer != "" || len(s.Messages) != 2 {
				t.Fatal(err, answer, len(s.Messages))
			}
			events, _ := readHarnessEvents(t, state)
			if len(events) != 4 || events[2].Outcome != "incomplete" || events[3].Outcome != "failed" {
				t.Fatal(events)
			}
			if strings.Contains(end, "8176") && (s.Usage.Input != 8176 || s.Usage.Output != 16 || events[2].ErrorCategory != "context_truncated") {
				t.Fatal(s.Usage, events)
			}
		})
	}
}
