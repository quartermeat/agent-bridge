package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
				if got := strings.TrimSpace(readLog(t, logDir, "cwd1")); got != filepath.Join(stateDir, "captain") {
					t.Fatalf("runner cwd %q", got)
				}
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

func TestCaptainJobRecordLifecycle(t *testing.T) {
	_, stateDir := fakeClaude(t, "ok")
	mailbox := t.TempDir()
	oldCwd, _ := os.Getwd()
	defer os.Chdir(oldCwd)
	if err := captainCommand([]string{"--no-crewmate", "--turns", "1", "--mailbox", mailbox, "--state-dir", stateDir}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(stateDir, "jobs"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("job entries: %v %v", entries, err)
	}
	j, err := readJob(entries[0].Name())
	if err != nil || j.Role != "captain" || j.Agent != "claude" || j.Status != "completed" || j.WorkerPID != os.Getpid() || j.WorkerStart != processStart(os.Getpid()) {
		t.Fatalf("captain job: %+v %v", j, err)
	}
}

func TestCaptainStartsCrewmateAndRoutesAsk(t *testing.T) {
	_, stateDir := fakeClaude(t, "ok")
	mailbox := t.TempDir()
	bin := filepath.Join(t.TempDir(), "agent-bridge")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	cmd := exec.Command(bin, "captain", "--mailbox", mailbox, "--state-dir", stateDir, "--interval", "1s")
	cmd.Env = os.Environ()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	var captain, crewmate Job
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		entries, _ := os.ReadDir(filepath.Join(stateDir, "jobs"))
		for _, entry := range entries {
			j, err := readJob(entry.Name())
			if err != nil {
				continue
			}
			if j.Role == "captain" {
				captain = j
			} else if j.Role == "crewmate" {
				crewmate = j
			}
		}
		if captain.Status == "running" && crewmate.Status == "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if captain.Status != "running" || crewmate.Status != "running" || crewmate.SpawnedBy == nil || crewmate.SpawnedBy.AgentID != captain.ID || crewmate.Profile != "claude-deep" {
		t.Fatalf("captain=%+v crewmate=%+v", captain, crewmate)
	}
	// Let the child establish its EOF cursor before sending a new request.
	time.Sleep(250 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	answer := captainAskCrewmate(ctx, mailbox, "test lookup")
	b, _ := json.Marshal(answer)
	if !bytes.Contains(b, []byte("spoken reply")) {
		t.Fatalf("ask_crewmate: %s", b)
	}
	if err := os.WriteFile(filepath.Join(mailbox, "captain.stop"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("captain did not stop")
	}
	for _, id := range []string{captain.ID, crewmate.ID} {
		j, err := readJob(id)
		if err != nil || j.Status != "completed" {
			t.Fatalf("stopped job %s: %+v %v", id, j, err)
		}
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

func TestCaptainGoalFileReRead(t *testing.T) {
	logDir, stateDir := fakeClaude(t, "ok")
	goalFile := filepath.Join(t.TempDir(), "goal.txt")
	mailbox := t.TempDir()
	notes := defaultCaptainNotes(stateDir)
	if err := captainNote(notes, "progress", "Hotbar 4 restores water"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goalFile, []byte("first goal"), 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- runCaptain(context.Background(), mailbox, stateDir, notes, "fallback", 2, 500*time.Millisecond, func(string, ...any) {}, goalFile)
	}()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(logDir, "stdin1")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.WriteFile(goalFile, []byte("second goal"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := readLog(t, logDir, "stdin1"); !strings.Contains(got, "first goal") || !strings.Contains(got, "What we've learned so far") || !strings.Contains(got, "Hotbar 4 restores water") {
		t.Fatal(got)
	}
	if got := readLog(t, logDir, "stdin2"); !strings.Contains(got, "second goal") {
		t.Fatal(got)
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
	want := []string{"game_state", "player_state", "inventory", "containers", "quests", "bindings", "drone_state", "nearby", "find", "inspect", "snapshot", "game_notes", "move", "move_to", "turn", "look_at", "jump", "stop", "action_status", "wait", "screenshot", "key", "click", "mouse_look", "move_mouse", "click_at", "ask_crewmate", "note"}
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
	pngData := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x05\x00\x00\x00\x02\x07")
	frame := &captainFrame{}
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
			if args[0] == "getwindowgeometry" {
				return []byte("Window 123\n  Position: 0,0\n  Geometry: 1718x696\n"), nil
			}
		case "import":
			return pngData, nil
		case "convert":
			if !bytes.Equal(input, pngData) {
				return nil, errors.New("missing input")
			}
			return pngData, nil
		}
		return nil, nil
	}
	b, err := captainScreenshot(context.Background(), runner, frame)
	if err != nil || !bytes.Equal(b, pngData) || frame.width != 1280 || frame.windowW != 1718 {
		t.Fatalf("screenshot %q %v", b, err)
	}
	if err := captainInput(context.Background(), runner, frame, "key", map[string]any{"key": "F12", "hold_ms": 1.0}); err != nil {
		t.Fatal(err)
	}
	if err := captainInput(context.Background(), runner, frame, "key", map[string]any{"key": "Escape", "hold_ms": 0.0}); err != nil {
		t.Fatal(err)
	}
	if err := captainInput(context.Background(), runner, frame, "mouse_look", map[string]any{"dx": 20.0, "dy": -4.0}); err != nil {
		t.Fatal(err)
	}
	if err := captainInput(context.Background(), runner, frame, "move_mouse", map[string]any{"x": 640.0, "y": 259.0}); err != nil {
		t.Fatal(err)
	}
	if err := captainInput(context.Background(), runner, frame, "click_at", map[string]any{"x": 640.0, "y": 259.0}); err != nil {
		t.Fatal(err)
	}
	if err := captainInput(context.Background(), runner, frame, "click_at", map[string]any{"x": 1280.0, "y": 1.0}); err == nil {
		t.Fatal("accepted out-of-bounds coordinate")
	}
	for _, bad := range []string{"ctrl+alt+Delete", "a;b", "Super_L", "Return --clearmodifiers"} {
		if err := captainInput(context.Background(), runner, frame, "key", map[string]any{"key": bad}); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	joined := strings.Join(calls, "|")
	for _, want := range []string{"xdotool mousemove --window 123 859 347", "xdotool mousedown 1", "xdotool mouseup 1"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q: %s", want, joined)
		}
	}
	for _, want := range []string{"xdotool search --name ^StarRupture", "import -window 123 png:-", "convert png:- -resize 1280x> png:-", "xdotool windowactivate --sync 123", "xdotool keydown F12", "xdotool keyup F12", "xdotool keydown Escape", "xdotool keyup Escape", "xdotool mousemove_relative -- 20 -4"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q: %s", want, joined)
		}
	}
	missing := func(_ context.Context, _ []byte, _ string, _ ...string) ([]byte, error) {
		return nil, errors.New("no window")
	}
	if _, err := captainScreenshot(context.Background(), missing, frame); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing window: %v", err)
	}
}

func TestCaptainKeyNames(t *testing.T) {
	for input, want := range map[string]string{"space": "space", "Space": "space", "Return": "Return", "Enter": "Return", "BackSpace": "BackSpace", "Delete": "Delete", "Home": "Home", "End": "End", "Page_Up": "Page_Up", "Page_Down": "Page_Down", "grave": "grave", "SHIFT+Space": "shift+space", "ctrl+a": "ctrl+a"} {
		got, ok := captainKey(input)
		if !ok || got != want {
			t.Fatalf("%q = %q, %v", input, got, ok)
		}
	}
	for _, input := range []string{"ctrl+alt+Delete", "ctrl+Delete", "alt+a", "shift+ctrl+a", "a;b"} {
		if _, ok := captainKey(input); ok {
			t.Fatalf("accepted %q", input)
		}
	}
}

func TestCaptainScreenshotGeometryChanges(t *testing.T) {
	frame := &captainFrame{}
	windowW, windowH, imageW, imageH := 1718, 696, 1280, 519
	var calls []string
	runner := func(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch name {
		case "xdotool":
			if args[0] == "search" {
				return []byte("123\n"), nil
			}
			if args[0] == "getwindowgeometry" {
				return []byte(fmt.Sprintf("Geometry: %dx%d\n", windowW, windowH)), nil
			}
		case "import", "convert":
			b := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x00\x00\x00\x00\x00\x00")
			binary.BigEndian.PutUint32(b[16:20], uint32(imageW))
			binary.BigEndian.PutUint32(b[20:24], uint32(imageH))
			return b, nil
		}
		return nil, nil
	}
	for _, tc := range []struct{ windowW, imageW, imageH int }{{1718, 1280, 519}, {858, 858, 696}} {
		windowW, imageW, imageH = tc.windowW, tc.imageW, tc.imageH
		result := captainCall(context.Background(), t.TempDir(), "", runner, frame, "screenshot", json.RawMessage(`{}`))
		if result["isError"] != false || frame.windowW != windowW || frame.width != imageW {
			t.Fatalf("frame %+v result %#v", frame, result)
		}
		content := result["content"].([]any)
		var dims map[string]int
		if err := json.Unmarshal([]byte(content[0].(map[string]string)["text"]), &dims); err != nil || dims["width"] != imageW || dims["height"] != imageH || dims["window_w"] != windowW || dims["window_h"] != windowH {
			t.Fatalf("dimensions %v %v", dims, err)
		}
		if err := captainInput(context.Background(), runner, frame, "move_mouse", map[string]any{"x": float64(imageW / 2), "y": float64(imageH / 2)}); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(strings.Join(calls, "|"), "xdotool mousemove --window 123 429 348") {
		t.Fatalf("resized mapping: %v", calls)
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
