package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCarlRestartCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AGENT_BRIDGE_ACTIVITY_DIR", t.TempDir())
	t.Setenv("OLLAMA_HOST", "127.0.0.1:11439")
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/tags", "/api/ps":
			return grokResponse(200, `{"models":[{"name":"first"},{"name":"second"}]}`), nil
		case "/api/show":
			return grokResponse(200, `{}`), nil
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			return grokResponse(404, ""), nil
		}
	})
	input, err := os.Open(lqInput(t, "/help\n/model second\n/context 8192\n/restart --worker\n /restart \n/context auto\n/restart\n/exit\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	old := os.Stdin
	os.Stdin = input
	defer func() { os.Stdin = old }()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	auth, calls := 0, 0
	out, err := lqCapture(t, func() error {
		return runLocalHarnessWithExec("carl", []string{"--model", "first", "--cwd", dir},
			func() error { auth++; return nil }, func(path string, argv, env []string) error {
				calls++
				want := []string{"carl", "--model", "second", "--cwd", dir}
				if calls == 1 {
					want = append(want, "--context-limit", "8192")
				}
				if auth != 1 || path != exe || !slices.Equal(argv, want) || !slices.Contains(env, "OLLAMA_HOST=127.0.0.1:11439") {
					t.Errorf("unexpected restart %q %q", path, argv)
				}
				return errors.New("simulated exec failure")
			})
	})
	if err != nil || calls != 2 || !strings.Contains(out, "/restart ") || !strings.Contains(out, "without arguments") || !strings.Contains(out, "fresh chat") {
		t.Fatal(err, calls, out)
	}
}

func TestCarlRestartGuards(t *testing.T) {
	s := harnessSession{Model: "fixture", Cwd: "/tmp/project with spaces", ActivityPath: filepath.Join(t.TempDir(), "activity.json")}
	s.Messages = []harnessMessage{{Role: "user", Content: "keep this"}}
	s.pressure.note = "keep note"
	q := newChatTimerQueue(&s)
	s.Timers = q
	calls := 0
	failure := errors.New("missing binary")
	restart := func() error {
		return s.restartCarl("agent-bridge local", func(path string, args, env []string) error {
			calls++
			if s.Activity.Phase != "exit" || !slices.Equal(args, []string{"agent-bridge", "local", "--model", "fixture", "--cwd", s.Cwd}) {
				t.Fatal(s.Activity.Phase, args)
			}
			return failure
		})
	}
	q.active["timer"] = &chatTimer{}
	if err := restart(); err == nil || !strings.Contains(err.Error(), "timer") {
		t.Fatal(err)
	}
	q.pending = []*chatTimer{q.active["timer"]}
	delete(q.active, "timer")
	if err := restart(); err == nil || !strings.Contains(err.Error(), "timer") || calls != 0 {
		t.Fatal(err, calls)
	}
	q.pop()
	if err := restart(); err != failure || calls != 1 || s.Activity.Phase != "ready" || s.pressure.note != "keep note" || s.Messages[0].Content != "keep this" {
		t.Fatal(err, calls, s.Activity.Phase)
	}
}

// Run a copy of this test, replace that copy with echo, then let it exec.
// Only the freshly installed image will echo the reconstructed arguments.
func TestCarlRestartUpdatedImage(t *testing.T) {
	if os.Getenv("CARL_TEST_RESTART_CHILD") == "1" {
		if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
		s := harnessSession{Model: "fixture", Cwd: "/tmp", Timers: &chatTimerQueue{}}
		t.Fatal(s.restartCarl("carl", syscall.Exec))
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "carl")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/bin/echo", path+".new"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-test.run=^TestCarlRestartUpdatedImage$")
	cmd.Env = append(os.Environ(), "CARL_TEST_RESTART_CHILD=1", "TMPDIR="+dir)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(in, "\n"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil || strings.TrimSpace(output.String()) != "--model fixture --cwd /tmp" {
		t.Fatal(err, output.String())
	}
}
