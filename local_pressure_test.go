package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPressureTransitions(t *testing.T) {
	var out bytes.Buffer
	s := harnessSession{Role: "epm", Interactive: true, Output: &out}
	if !s.pressureEnabled(false) || s.pressureEnabled(true) {
		t.Fatal("terminal scope")
	}
	for _, other := range []*harnessSession{
		{Role: "epm"}, {Role: "coder", Interactive: true}, {Role: "epm", Interactive: true, PhonePrompt: true},
		{Role: "epm", Interactive: true, PhoneCommission: true}, {Role: "epm", Interactive: true, PromptFile: true},
		{Role: "epm", Interactive: true, JobID: "job"}, {Role: "epm", Interactive: true, DirectWorker: true},
	} {
		if other.pressureEnabled(false) {
			t.Fatal("automation opted into pressure")
		}
	}
	for _, tt := range []struct {
		percent int
		level   pressureLevel
		notice  string
	}{
		{20, calm, ""}, {55, strained, "low on space"}, {53, strained, ""},
		{75, frustrated, "frustrated"}, {72, frustrated, ""}, {90, overwhelmed, "overwhelmed"}, {91, overwhelmed, ""}, {85, overwhelmed, ""},
		{35, calm, "relief"}, {34, calm, ""},
	} {
		history := []harnessMessage{{Role: "system", Content: "rules"}, {Role: "user", Content: strings.Repeat("a", (tt.percent*10-16)*3)}}
		out.Reset()
		fitted, removed := s.pressureRequest(history, history, 0, 1000+harnessMessageTokens(history[:1]))
		if s.pressure.level != tt.level || !strings.Contains(out.String(), tt.notice) || (tt.notice == "" && out.Len() != 0) {
			t.Fatalf("%d%% got %v %q", tt.percent, s.pressure.level, out.String())
		}
		if removed != 0 || history[0].Content != "rules" || !strings.Contains(fitted[0].Content, pressureCue[tt.level].style) {
			t.Fatal("style leak or missing style")
		}
		if out.Len() > 0 {
			t.Logf("%d%% %s", tt.percent, strings.TrimSpace(out.String()))
		}
	}
}

func TestPressureToolSaturation(t *testing.T) {
	s := harnessSession{Role: "epm", Interactive: true}
	tools := s.tools()
	budget := harnessMessageBudget(tools, 8192)
	msgs := []harnessMessage{
		{Role: "system", Content: "rules"}, {Role: "user", Content: "investigate"},
		{Role: "assistant", ToolCalls: []harnessCall{{}, {}}}, {Role: "tool", Content: strings.Repeat("x", 25000)},
		{Role: "tool", Content: "latest evidence"},
	}
	fitted, n, err := compactHarnessRequest(msgs, tools, 8192)
	if err != nil {
		t.Fatal(err)
	}
	got, n := s.pressureRequest(msgs, fitted, n, budget)
	if n != 0 || !strings.Contains(got[0].Content, pressureCue[overwhelmed].style) || harnessMessageTokens(got) > budget || got[4].Content != "latest evidence" || len(got[2].ToolCalls) != 2 || len(msgs[3].Content) != 25000 {
		t.Fatal("lost evidence, pairing, instruction or budget")
	}
	// If the only space belongs to the latest result, it wins over style.
	tiny := []harnessMessage{msgs[0], msgs[1], msgs[4]}
	s.pressure.note = "old"
	got, n = s.pressureRequest(tiny, tiny, 0, harnessMessageTokens(tiny))
	if n != 0 || !reflect.DeepEqual(got, tiny) {
		t.Fatal("optional text displaced required evidence")
	}
}

func TestPressureNote(t *testing.T) {
	exchanges := []harnessMessage{
		{Role: "system", Content: "system-secret"},
		{Role: "user", Content: "Check /home/quartermeat/work/verdant"},
		{Role: "assistant", Content: "tool-plan", ToolCalls: []harnessCall{{}}},
		{Role: "tool", Content: "raw-tool"},
		{Role: "assistant", Content: "Result ready. " + strings.Repeat("more ", 100), Thinking: "private reasoning"},
		{Role: "assistant", Content: "timer-event"},
		{Role: "user", Content: "password 123"}, {Role: "assistant", Content: "sensitive"},
		{Role: "user", Content: "new task"}, {Role: "assistant", Content: "secret 321"},
	}
	n := conversationNote(exchanges)
	if !strings.Contains(n, "verdant") || !strings.Contains(n, "Result ready") || len(n) > 400 {
		t.Fatal("lost safe excerpt")
	}
	for _, bad := range []string{"system-secret", "tool-plan", "raw-tool", "private reasoning", "timer-event", "sensitive", "123", "321"} {
		if strings.Contains(n, bad) {
			t.Fatalf("note leaked %q", bad)
		}
	}
}

func pressureTestState(t *testing.T) {
	t.Helper()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	now := time.Now()
	if err := publishSnapshot(Snapshot{Version: 1, SampledAt: now}); err != nil {
		t.Fatal(err)
	}
	path, err := systemCheckPath()
	if err != nil {
		t.Fatal(err)
	}
	if err = systemCheckAppend(path, systemCheckRecord{Version: 1, Time: now, Result: "ok"}); err != nil {
		t.Fatal(err)
	}
}

func TestPressureInteractive(t *testing.T) {
	pressureTestState(t)
	var out bytes.Buffer
	s := harnessSession{Model: "m", Role: "epm", Interactive: true, Output: &out, Cwd: t.TempDir(), ContextLimit: 8192, HandoffLoaded: true}
	s.Messages = []harnessMessage{
		{Role: "system", Content: "rules"}, {Role: "user", Content: "Inspect Verdant"},
		{Role: "assistant", ToolCalls: []harnessCall{{}}}, {Role: "tool", Content: strings.Repeat("old data ", 2500)},
		{Role: "assistant", Content: "Walking works."},
	}
	n := 0
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		n++
		var b struct {
			Messages []harnessMessage
			Tools    []map[string]any
			Options  struct {
				NumCtx int `json:"num_ctx"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Fatal(err)
		}
		m := b.Messages
		if b.Options.NumCtx != 8192 || harnessMessageTokens(m) > harnessMessageBudget(b.Tools, 8192) || m[1].Role != "assistant" || !strings.Contains(m[1].Content, "Inspect Verdant") || !strings.Contains(m[1].Content, "Walking works.") || strings.Contains(m[0].Content, "Inspect Verdant") || m[len(m)-1].Content != "Continue" {
			t.Fatal("bad note role, evidence, prompt or budget")
		}
		return harnessResponse(`{"message":{"role":"assistant","content":"Continuing."},"done":true}`), nil
	})
	for range 2 {
		if _, err := s.turn(context.Background(), "Continue", "http://ollama.test"); err != nil {
			t.Fatal(err)
		}
	}
	t.Log(out.String())
	if n != 2 || strings.Count(out.String(), "short note") != 1 || strings.Count(out.String(), "relief") != 1 || strings.Contains(out.String(), "overwhelmed") || strings.Contains(out.String(), "Verdant") || len(s.Messages) != 5 || s.Messages[0].Content != "rules" || s.pressure.note == "" {
		t.Fatal("repeated status, unexpected request, or history leak")
	}
	s.clearConversation()
	if len(s.Messages) != 0 || s.pressure != (conversationPressure{}) {
		t.Fatal("reset failed")
	}
}

func TestPressureInteractiveFallback(t *testing.T) {
	pressureTestState(t)
	s := harnessSession{Model: "m", Role: "epm", Interactive: true, Cwd: t.TempDir(), ContextLimit: 8192, HandoffLoaded: true}
	n := 0
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		n++
		var b struct {
			Messages []harnessMessage
			Tools    []map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Fatal(err)
		}
		m := b.Messages
		budget := harnessMessageBudget(b.Tools, 8192)
		if n == 1 {
			// Force AB-040 by exceeding the budget with the call itself.
			if len(b.Tools) == 0 {
				t.Fatal("tools missing")
			}
			text := strings.Repeat("x", 3*(budget-harnessMessageTokens(m)+10))
			return harnessResponse(fmt.Sprintf(`{"message":{"role":"assistant","content":%q,"tool_calls":[{"function":{"name":"list_files","arguments":{"path":"."}}}]},"done":true}`, text)), nil
		}
		if n != 2 || len(b.Tools) > 0 || harnessMessageTokens(m) > budget || len(m) != 5 || len(m[2].ToolCalls) != 1 || m[3].Role != "tool" || !strings.Contains(m[4].Content, "Do not call tools") {
			t.Fatal("fallback pairing, budget or controls lost")
		}
		return harnessResponse(`{"message":{"role":"assistant","content":"Done."},"done":true}`), nil
	})
	if result, err := s.turn(context.Background(), "Look around", "http://ollama.test"); err != nil || n != 2 || result != "Done." {
		t.Fatal(n, result, err)
	}
}
