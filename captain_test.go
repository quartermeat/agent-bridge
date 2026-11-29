package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCaptainLoopTurnsStopAndUsage(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		turns      int
		stop       bool
		want       int
	}{
		{"turns", "ok", 2, false, 2}, {"stop", "ok", 0, true, 0}, {"usage", "usage", 0, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logDir, stateDir := fakeClaude(t, tc.mode)
			mailbox := t.TempDir()
			if tc.stop {
				_ = os.WriteFile(filepath.Join(mailbox, "captain.stop"), []byte(""), 0600)
			}
			var logs []string
			err := runCaptain(context.Background(), mailbox, stateDir, filepath.Join(stateDir, "captain", "notes.md"), "Test goal", tc.turns, 0, func(format string, args ...any) { logs = append(logs, format) })
			if err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(filepath.Join(mailbox, "reply.jsonl"))
			if tc.mode == "usage" && !strings.Contains(strings.Join(logs, " "), "usage limit") {
				t.Fatal(logs)
			}
			if tc.want == 0 && len(b) != 0 {
				t.Fatalf("unexpected reply %s", b)
			}
			if tc.want > 0 && tc.mode == "ok" {
				if got := bytes.Count(b, []byte(`"kind":"captain"`)); got != tc.want {
					t.Fatalf("replies %d: %s", got, b)
				}
				args := readLog(t, logDir, "args1")
				for _, part := range []string{"--tools=\n", "--allowed-tools=mcp__captain__*\n", "--strict-mcp-config\n", "--permission-mode\ndontAsk\n"} {
					if !strings.Contains(args, part) {
						t.Fatalf("missing %q in %q", part, args)
					}
				}
				if !strings.Contains(readLog(t, logDir, "stdin1"), "Test goal") {
					t.Fatal("goal not passed")
				}
				if tc.want == 2 && !strings.Contains(readLog(t, logDir, "args2"), "--resume\nsess-1") {
					t.Fatal("session not resumed")
				}
			}
		})
	}
}

func TestCaptainStopFileCancelsActiveTurn(t *testing.T) {
	logDir, stateDir := fakeClaude(t, "sleep")
	mailbox := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- runCaptain(context.Background(), mailbox, stateDir, filepath.Join(stateDir, "captain", "notes.md"), "Wait", 0, 5*time.Second, func(string, ...any) {})
	}()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(logDir, "args1")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(logDir, "args1")); err != nil {
		t.Fatal("turn did not start")
	}
	if err := os.WriteFile(filepath.Join(mailbox, "captain.stop"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stop file did not cancel turn")
	}
}

func TestCaptainMCPAllowlist(t *testing.T) {
	var out bytes.Buffer
	if err := serveCaptainMCP(context.Background(), strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}\n"), &out, t.TempDir(), filepath.Join(t.TempDir(), "notes.md"), nil); err != nil {
		t.Fatal(err)
	}
	var message struct {
		Result struct {
			Tools []crewmateTool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &message); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range message.Result.Tools {
		names = append(names, tool.Name)
	}
	want := []string{"game_state", "player_state", "inventory", "drone_state", "nearby", "find", "inspect", "snapshot", "move", "move_to", "turn", "look_at", "jump", "stop", "action_status", "screenshot", "key", "click", "mouse_look", "ask_crewmate", "note"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("tools: %v", names)
	}
}

func TestCaptainActionTimeout(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		want time.Duration
	}{
		{"move", map[string]any{"direction": "forward", "seconds": 1.5}, 6500 * time.Millisecond},
		{"move_to", map[string]any{"x": 1.0, "y": 2.0}, 35 * time.Second},
		{"move_to", map[string]any{"x": 1.0, "y": 2.0, "timeout_s": 4.0}, 9 * time.Second},
		{"turn", map[string]any{}, 5 * time.Second},
	} {
		got, err := captainActionTimeout(tc.name, tc.args)
		if err != nil || got != tc.want {
			t.Fatalf("%s %v %v", tc.name, got, err)
		}
	}
	if _, err := captainActionTimeout("move", map[string]any{"direction": "back", "seconds": 6.0}); err == nil {
		t.Fatal("accepted long move")
	}
}

func TestCaptainScreenshotAndInputFakes(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	runner := func(_ context.Context, input []byte, name string, args ...string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch name {
		case "xdotool":
			if args[0] == "search" {
				return []byte("123\n"), nil
			}
		case "import":
			return []byte("PNG"), nil
		case "convert":
			if string(input) != "PNG" {
				return nil, errors.New("missing input")
			}
			return []byte("small"), nil
		}
		return nil, nil
	}
	b, err := captainScreenshot(context.Background(), runner)
	if err != nil || string(b) != "small" {
		t.Fatalf("screenshot %q %v", b, err)
	}
	if err := captainInput(context.Background(), runner, "key", map[string]any{"key": "F12", "hold_ms": 1.0}); err != nil {
		t.Fatal(err)
	}
	if err := captainInput(context.Background(), runner, "mouse_look", map[string]any{"dx": 20.0, "dy": -4.0}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"ctrl+alt+Delete", "a;b", "Super_L", "Return --clearmodifiers"} {
		if err := captainInput(context.Background(), runner, "key", map[string]any{"key": bad}); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	joined := strings.Join(calls, "|")
	for _, want := range []string{"xdotool search --name ^StarRupture", "import -window 123 png:-", "convert png:- -resize 1280x> png:-", "xdotool windowactivate --sync 123", "xdotool keydown F12", "xdotool keyup F12", "xdotool mousemove_relative -- 20 -4"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q: %s", want, joined)
		}
	}
	missing := func(_ context.Context, _ []byte, _ string, _ ...string) ([]byte, error) {
		return nil, errors.New("no window")
	}
	if _, err := captainScreenshot(context.Background(), missing); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing window: %v", err)
	}
}

func TestCaptainAskCrewmateAndNote(t *testing.T) {
	mailbox := t.TempDir()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			b, err := os.ReadFile(filepath.Join(mailbox, "say.jsonl"))
			if err == nil {
				var say crewmateSay
				if json.Unmarshal(bytes.TrimSpace(b), &say) == nil && say.From == "captain" && say.Text == "where?" {
					_ = crewmateAppend(filepath.Join(mailbox, "reply.jsonl"), map[string]any{"v": 1, "id": say.ID, "kind": "status", "text": "thinking"})
					_ = crewmateAppend(filepath.Join(mailbox, "reply.jsonl"), map[string]any{"v": 1, "id": say.ID, "kind": "reply", "text": "12.5 m"})
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	result := captainAskCrewmate(context.Background(), mailbox, "where?")
	<-done
	if result["isError"] != false || result["content"].([]any)[0].(map[string]string)["text"] != "12.5 m" {
		t.Fatalf("reply %#v", result)
	}
	path := filepath.Join(t.TempDir(), "private", "notes.md")
	if err := captainNote(path, "crewmate-gap", "Need exact ore count"); err != nil {
		t.Fatal(err)
	}
	dir, _ := os.Stat(filepath.Dir(path))
	file, _ := os.Stat(path)
	if dir.Mode().Perm() != 0700 || file.Mode().Perm() != 0600 {
		t.Fatalf("perms %v %v", dir.Mode(), file.Mode())
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "[crewmate-gap] Need exact ore count") {
		t.Fatalf("note %s", b)
	}
}
