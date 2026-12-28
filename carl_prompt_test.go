package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// Run the normal chat loop in a disposable terminal. A fake transport echoes
// the actual request, so assertions check submitted text, not just screen echo.
func promptChild(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AGENT_BRIDGE_ACTIVITY_DIR", t.TempDir())
	pressureTestState(t)
	saved, err := getTermios(0)
	if err != nil {
		t.Fatal(err)
	}
	checkCooked := func() error {
		current, err := getTermios(0)
		if err != nil || current != saved {
			return fmt.Errorf("terminal not restored: %v", err)
		}
		return nil
	}
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/tags", "/api/ps":
			return grokResponse(200, `{"models":[{"name":"test"}]}`), nil
		case "/api/show":
			return grokResponse(200, `{}`), nil
		case "/api/chat":
			var req struct{ Messages []harnessMessage }
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				return nil, err
			}
			input := req.Messages[len(req.Messages)-1].Content
			if strings.HasPrefix(input, "Timer event:") {
				return harnessResponse(`{"message":{"role":"assistant","content":"ping"},"done":true}`), nil
			}
			if err := checkCooked(); err != nil {
				return nil, err
			}
			b, _ := json.Marshal("received " + input + "!")
			return harnessResponse(fmt.Sprintf(`{"message":{"role":"assistant","content":%s},"done":true}`, b)), nil
		}
		return nil, errors.New("unexpected request")
	})
	err = runLocalHarnessWithExec("carl", []string{"--model", "test", "--cwd", dir}, checkCooked, func(string, []string, []string) error { return checkCooked() })
	if err != nil {
		t.Fatal(err)
	}
	if err := checkCooked(); err != nil {
		t.Fatal(err)
	}
	fmt.Println("terminal restored")
}

func TestCarlPromptPTY(t *testing.T) {
	if os.Getenv("CARL_PROMPT_TEST_CHILD") == "1" {
		promptChild(t)
		return
	}
	for _, end := range []string{"/restart\r", "\x04", "\x03", "SIGTERM"} {
		t.Run(fmt.Sprintf("end-%q", end), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCarlPromptPTY$")
			cmd.Env = append(os.Environ(), "CARL_PROMPT_TEST_CHILD=1")
			master, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 30})
			if err != nil {
				t.Fatal(err)
			}
			defer master.Close()
			reader := bufio.NewReader(master)
			until := func(marker string) {
				t.Helper()
				var seen bytes.Buffer
				for !bytes.HasSuffix(seen.Bytes(), []byte(marker)) {
					b, err := reader.ReadByte()
					if err != nil {
						t.Fatalf("waiting for %q: %v, got %q", marker, err, seen.String())
					}
					seen.WriteByte(b)
				}
			}
			send := func(text string) {
				t.Helper()
				if _, err := io.WriteString(master, text); err != nil {
					t.Fatal(err)
				}
			}
			next := func() { t.Helper(); until("\x1b[?2004hcarl> ") }
			check := func(keys, want string) {
				t.Helper()
				send(keys + "\r")
				until("received " + want + "!")
				next()
			}
			next()
			if end == "/restart\r" {
				check("aéc\x1b[D\x1b[D\x1b[Cβ", "aéβc")
				check("draft\x1b[A\x1b[B", "draft")
				check("\x1b[A\x1b[A\x1b[D\x7f", "aéc")
				check("cat\x1b[H\x1b[3~b\x1b[F!", "bat!")
				check("\x1b[3~test\x1bODX", "tesXt")
				check(strings.Repeat("abc", 30)+"\x1bOH_X\x1bOF?", "_X"+strings.Repeat("abc", 30)+"?")
				check("\x1b[200~pasted\r/exit\ntext\x1b[201~", "pasted /exit text")
				long := strings.Repeat("résumé ", 620) + "end"
				check("\x1b[200~"+long+"\x1b[201~", long)
				check(long, long)
				for _, reset := range []string{"/clear", "/model test"} {
					send(reset + "\r")
					next()
					check("\x1b[Afresh", "fresh")
				}
				send("/timer 1s\r")
				next()
				send("keep")
				until("ping")
				until("carl> keep")
				check("\x1b[D!", "kee!p")
				send("resume")
				until("resume")
				if err := cmd.Process.Signal(syscall.SIGTSTP); err != nil {
					t.Fatal(err)
				}
				until("\x1b[?2004l")
				var status syscall.WaitStatus
				if _, err := syscall.Wait4(cmd.Process.Pid, &status, syscall.WUNTRACED, nil); err != nil || !status.Stopped() {
					t.Fatalf("suspend: %v, %v", status, err)
				}
				if mode, err := getTermios(int(master.Fd())); err != nil || mode.Lflag&syscall.ICANON == 0 {
					t.Fatal("suspended with editor still active", err)
				}
				if err := cmd.Process.Signal(syscall.SIGCONT); err != nil {
					t.Fatal(err)
				}
				until("carl> resume")
				check("d", "resumed")
			}
			if end == "SIGTERM" {
				if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
					t.Fatal(err)
				}
			} else {
				send(end)
			}
			until("terminal restored")
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
