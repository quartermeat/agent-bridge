package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func phoneCarlTestRun(base, profile string, tools map[string]func(context.Context) (string, error)) phoneCarlRun {
	return phoneCarlRun{Base: base, Model: "test-model", JobID: "signed-job", Profile: profile,
		System: "fixed system", User: "fixed user", Tools: tools}
}

type phoneCarlTransport func(*http.Request) (*http.Response, error)

func (f phoneCarlTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func phoneCarlMock(t *testing.T, handler func(*http.Request) string) {
	t.Helper()
	previous := ollamaHTTPClient
	ollamaHTTPClient = &http.Client{Transport: phoneCarlTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(handler(r))), Header: make(http.Header)}, nil
	})}
	t.Cleanup(func() { ollamaHTTPClient = previous })
}

func TestPhoneCarlModelLoop(t *testing.T) {
	requests := 0
	called := 0
	phoneCarlMock(t, func(r *http.Request) string {
		requests++
		if r.URL.Path != "/api/chat" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var request struct {
			Model    string           `json:"model"`
			Messages []harnessMessage `json:"messages"`
			Tools    []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if request.Model != "test-model" || len(request.Tools) != 1 || request.Tools[0].Function.Name != "start_one_coder" {
			t.Errorf("unexpected model/tools: %+v", request)
		}
		if requests == 1 {
			if len(request.Messages) != 2 || request.Messages[0].Content != "fixed system" || request.Messages[1].Content != "fixed user" {
				t.Errorf("unexpected initial messages: %+v", request.Messages)
			}
			return `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"start_one_coder","arguments":{}}}]},"prompt_eval_count":7,"eval_count":3}`
		} else {
			if len(request.Messages) != 4 || request.Messages[3].Role != "tool" || request.Messages[3].Content != "verified-child-id" {
				t.Errorf("missing host result: %+v", request.Messages)
			}
			return `{"message":{"role":"assistant","content":"Child launched."},"prompt_eval_count":9,"eval_count":2}`
		}
	})
	run := phoneCarlTestRun("http://ollama.test", phoneCarlCoderProfile, map[string]func(context.Context) (string, error){
		"start_one_coder": func(context.Context) (string, error) { called++; return "verified-child-id", nil },
	})
	summary, usage, err := runPhoneCarl(context.Background(), run)
	if err != nil || summary != "Child launched." || called != 1 || requests != 2 || usage.Input != 16 || usage.Output != 5 {
		t.Fatalf("summary=%q usage=%+v err=%v called=%d requests=%d", summary, usage, err, called, requests)
	}
}

func TestPhoneCarlRejectsCrossProfileAndArgumentsBeforeDispatch(t *testing.T) {
	for _, tc := range []struct {
		name, profile, reply string
	}{
		{"cross-profile", phoneCarlReaderProfile, `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"start_one_coder","arguments":{}}}]}}`},
		{"arguments", phoneCarlCoderProfile, `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"start_one_coder","arguments":{"repo":"/tmp"}}}]}}`},
		{"mixed-batch", phoneCarlCoderProfile, `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"start_one_coder","arguments":{}}},{"function":{"name":"run_command","arguments":{}}}]}}`},
		{"null-arguments", phoneCarlCoderProfile, `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"start_one_coder","arguments":null}}]}}`},
		{"repeated-start", phoneCarlCoderProfile, `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"start_one_coder","arguments":{}}},{"function":{"name":"start_one_coder","arguments":{}}}]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			phoneCarlMock(t, func(*http.Request) string { return tc.reply })
			called := 0
			run := phoneCarlTestRun("http://ollama.test", tc.profile, map[string]func(context.Context) (string, error){
				"start_one_coder": func(context.Context) (string, error) { called++; return "bad", nil },
			})
			if tc.profile == phoneCarlReaderProfile {
				run.Tools = map[string]func(context.Context) (string, error){"read_relay": func(context.Context) (string, error) { called++; return "bad", nil }}
			}
			_, _, err := runPhoneCarl(context.Background(), run)
			if err == nil || called != 0 {
				t.Fatalf("expected rejected call without effects: err=%v called=%d", err, called)
			}
		})
	}
}

func TestPhoneCarlRejectsHostToolOutsideProfile(t *testing.T) {
	run := phoneCarlTestRun("http://127.0.0.1:1", phoneCarlReaderProfile, map[string]func(context.Context) (string, error){
		"send_phone_status": func(context.Context) (string, error) { t.Fatal("called"); return "", nil },
	})
	_, _, err := runPhoneCarl(context.Background(), run)
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("unexpected error: %v", err)
	}
}
