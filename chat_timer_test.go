package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func timerSession(t *testing.T) *harnessSession {
	t.Helper()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	s := &harnessSession{Model: "m", Cwd: t.TempDir(), Role: "epm", Interactive: true, Write: true, Yes: true, ContextLimit: harnessContextLimit, Output: &bytes.Buffer{}, Warnings: &bytes.Buffer{}}
	s.Timers = newChatTimerQueue(s)
	t.Cleanup(s.Timers.close)
	return s
}

func TestTimerDurationAndDirectRouting(t *testing.T) {
	s := timerSession(t)
	for _, tc := range []struct {
		line           string
		handled, armed bool
	}{
		{"/timer 5s", true, true}, {"ping me in 2 seconds", true, true}, {"set a timer for 5 minutes", true, true},
		{"set a timer for 0 seconds", true, false}, {"/timer nonsense", true, false},
		{"don't ping me in 2 seconds", false, false}, {"what if you ping me in 2 seconds?", false, false},
		{"set a timer for 5 minutes and run a command", false, false},
	} {
		before := len(s.Timers.active)
		handled, result := s.directTimer(tc.line)
		if handled != tc.handled || (len(s.Timers.active) == before+1) != tc.armed || (tc.armed && !strings.Contains(result, "armed")) {
			t.Fatalf("%q: handled=%t result=%q active=%d", tc.line, handled, result, len(s.Timers.active))
		}
	}
	for _, bad := range []string{"0s", "-1s", "1.5s", "25h", "999999999999999999999s", "5days"} {
		if _, err := parseChatTimerDuration(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if got := harnessTestCall(s, context.Background(), "start_timer", map[string]string{"duration": "1s", "callback_prompt": "say orange"}); !strings.Contains(got, "armed") {
		t.Fatal(got)
	}
	if !strings.Contains(s.systemPrompt(), "Only promise a timer after the tool confirms") {
		t.Fatal("timer instruction missing")
	}
	if len(s.Messages) < 3 || s.Messages[0].Role != "system" || s.Messages[1].Role != "user" || s.Messages[1].Content != "/timer 5s" || s.Messages[2].Role != "assistant" {
		t.Fatalf("direct timer history: %+v", s.Messages)
	}
	if got := harnessTestCall(&harnessSession{}, context.Background(), "start_timer", map[string]string{"duration": "1s"}); !strings.HasPrefix(got, "error:") {
		t.Fatal(got)
	}
}

func TestTimerModelToolAndAuthoredCallback(t *testing.T) {
	s := timerSession(t)
	var requests int
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/chat" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		requests++
		var body struct {
			Tools    []any            `json:"tools"`
			Messages []harnessMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if requests == 1 {
			found := false
			for _, tool := range body.Tools {
				if tool.(map[string]any)["function"].(map[string]any)["name"] == "start_timer" {
					found = true
				}
			}
			if !found {
				t.Fatal("timer tool missing")
			}
			return harnessResponse(`{"message":{"role":"assistant","tool_calls":[{"function":{"name":"start_timer","arguments":{"duration":"1s","callback_prompt":"Reply orange."}}}]},"done":true}`), nil
		}
		if requests == 2 {
			return harnessResponse(`{"message":{"role":"assistant","content":"Timer armed."},"done":true}`), nil
		}
		if len(body.Tools) != 0 || body.Messages[len(body.Messages)-1].Role != "user" || !strings.Contains(body.Messages[len(body.Messages)-1].Content, "Timer event:") || !strings.Contains(body.Messages[len(body.Messages)-1].Content, "Reply orange.") {
			t.Fatalf("callback request: %+v", body)
		}
		return harnessResponse(`{"message":{"role":"assistant","content":"orange"},"done":true}`), nil
	})
	if answer, err := s.turn(context.Background(), "Remind me with orange", "http://ollama.test"); err != nil || answer != "Timer armed." {
		t.Fatal(answer, err)
	}
	select {
	case <-s.Timers.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timer did not fire")
	}
	before := s.Output.(*bytes.Buffer).String()
	s.deliverTimers(context.Background(), "http://ollama.test", make(chan os.Signal))
	after := strings.TrimPrefix(s.Output.(*bytes.Buffer).String(), before)
	if after != "orange\n" || requests != 3 || s.Messages[len(s.Messages)-1].Content != "orange" || s.Messages[len(s.Messages)-2].Content != "Timer armed." {
		t.Fatalf("reply=%q requests=%d history length=%d", after, requests, len(s.Messages))
	}
	log, err := os.ReadFile(filepath.Join(os.Getenv("AGENT_BRIDGE_STATE_DIR"), "carl", "timers.jsonl"))
	if err != nil || !bytes.Contains(log, []byte(`"event":"armed"`)) || !bytes.Contains(log, []byte(`"event":"fired"`)) || !bytes.Contains(log, []byte(`"outcome":"delivered"`)) || bytes.Contains(log, []byte("Reply orange")) {
		t.Fatalf("log=%s err=%v", log, err)
	}
}

func TestTimerBusyDeliveryAndToolRefusal(t *testing.T) {
	s := timerSession(t)
	if got := s.startTimer("1s", "attempt tool"); !strings.Contains(got, "armed") {
		t.Fatal(got)
	}
	release := make(chan struct{})
	entered := make(chan struct{})
	var active, maxActive atomic.Int32
	var requests atomic.Int32
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/chat" {
			t.Fatalf("path %s", r.URL.Path)
		}
		n := active.Add(1)
		if n > maxActive.Load() {
			maxActive.Store(n)
		}
		defer active.Add(-1)
		if requests.Add(1) == 1 {
			close(entered)
			<-release
			return harnessResponse(`{"message":{"role":"assistant","content":"foreground"},"done":true}`), nil
		}
		var body struct {
			Tools []any `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Tools) != 0 {
			t.Error("callback sent tools")
		}
		return harnessResponse(`{"message":{"role":"assistant","tool_calls":[{"function":{"name":"run_command","arguments":{"command":"touch forbidden"}}}]},"done":true}`), nil
	})
	done := make(chan error, 1)
	go func() { _, err := s.turn(context.Background(), "hello", "http://ollama.test"); done <- err }()
	<-entered
	select {
	case <-s.Timers.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timer did not fire during foreground turn")
	}
	if requests.Load() != 1 {
		t.Fatal("callback started while busy")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	before := s.Output.(*bytes.Buffer).String()
	s.deliverTimers(context.Background(), "http://ollama.test", make(chan os.Signal))
	if requests.Load() != 2 || maxActive.Load() != 1 || s.Output.(*bytes.Buffer).String() != before || strings.Contains(s.Output.(*bytes.Buffer).String(), "forbidden") {
		t.Fatalf("requests=%d active=%d output=%q", requests.Load(), maxActive.Load(), s.Output.(*bytes.Buffer).String())
	}
	if _, err := os.Stat(filepath.Join(s.Cwd, "forbidden")); !os.IsNotExist(err) {
		t.Fatal("tool executed")
	}
	if len(s.Messages) != 3 || s.Messages[1].Role != "user" || s.Messages[2].Content != "foreground" {
		t.Fatalf("failed callback changed history length=%d", len(s.Messages))
	}
}

func TestTimerDefaultReplyAndFailure(t *testing.T) {
	s := timerSession(t)
	var requests atomic.Int32
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		var body struct {
			Tools    []any            `json:"tools"`
			Messages []harnessMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if len(body.Tools) != 0 || body.Messages[len(body.Messages)-1].Role != "user" || !strings.Contains(body.Messages[len(body.Messages)-1].Content, "Timer event:") || !strings.Contains(body.Messages[len(body.Messages)-1].Content, chatTimerDefaultPrompt) {
			t.Fatalf("callback request: %+v", body)
		}
		if requests.Add(1) == 1 {
			return harnessResponse(`{"message":{"role":"assistant","content":"ping"},"done":true}`), nil
		}
		return harnessResponse(`{"error":"model unavailable"}`), nil
	})
	if got := s.startTimer("1s", ""); !strings.Contains(got, "armed") {
		t.Fatal(got)
	}
	if got := s.startTimer("1s", ""); !strings.Contains(got, "armed") {
		t.Fatal(got)
	}
	select {
	case <-s.Timers.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timers did not fire")
	}
	// Wait for both to become pending before draining the queue.
	deadline := time.Now().Add(time.Second)
	for {
		s.Timers.mu.Lock()
		pending := len(s.Timers.pending)
		s.Timers.mu.Unlock()
		if pending == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second timer did not fire")
		}
		time.Sleep(time.Millisecond)
	}
	s.deliverTimers(context.Background(), "http://ollama.test", make(chan os.Signal))
	if requests.Load() != 2 || s.Output.(*bytes.Buffer).String() != "ping\n" || s.Messages[len(s.Messages)-1].Content != "ping" {
		t.Fatalf("requests=%d output=%q history=%+v", requests.Load(), s.Output.(*bytes.Buffer).String(), s.Messages)
	}
	s.deliverTimers(context.Background(), "http://ollama.test", make(chan os.Signal))
	if requests.Load() != 2 {
		t.Fatal("timer delivered twice")
	}
	if len(s.Messages) != 2 || s.Messages[0].Role != "system" || s.Messages[1].Role != "assistant" || s.Messages[1].Content != "ping" {
		t.Fatalf("failed callback polluted history: %+v", s.Messages)
	}
}

func TestTimerWakeTracksPendingAndHumanPriority(t *testing.T) {
	s := timerSession(t)
	q := s.Timers
	q.mu.Lock()
	q.pending = append(q.pending, &chatTimer{id: "one"})
	q.syncReadyLocked()
	q.mu.Unlock()
	// A timer wake can be selected with a ready human line. The CLI rearms
	// readiness before processing that line, including commands that continue.
	<-q.ready
	q.rearmReady()
	select {
	case <-q.ready:
	default:
		t.Fatal("pending callback stranded after human priority")
	}
	q.rearmReady()
	if got := q.pop(); got == nil || got.id != "one" {
		t.Fatalf("pop=%+v", got)
	}
	select {
	case <-q.ready:
		t.Fatal("stale wake after draining callback")
	default:
	}
	if got := q.pop(); got != nil {
		t.Fatalf("delivered twice: %+v", got)
	}
}

func TestTimerPopCloseOutcomeOrder(t *testing.T) {
	s := timerSession(t)
	q := s.Timers
	if got := s.startTimer("1s", ""); !strings.Contains(got, "armed") {
		t.Fatal(got)
	}
	select {
	case <-q.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timer did not fire")
	}
	claimed := make(chan *chatTimer, 1)
	go func() { claimed <- q.pop() }()
	q.close()
	if timer := <-claimed; timer != nil {
		q.log(timer, "outcome", "delivered")
	}
	path := filepath.Join(os.Getenv("AGENT_BRIDGE_STATE_DIR"), "carl", "timers.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var events []chatTimerEvent
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var event chatTimerEvent
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	if len(events) != 3 || events[0].Event != "armed" || events[1].Event != "fired" || events[2].Event != "outcome" {
		t.Fatalf("event order: %+v", events)
	}
}
