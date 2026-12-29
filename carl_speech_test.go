package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCarlSpeechControls(t *testing.T) {
	ctx := t.Context()
	var spoken []string
	cancelled := 0
	s := carlSpeech{play: func(ctx context.Context, text string, args []string) error {
		if strings.Join(args, " ") != "speak --voice rms --gain 0" {
			t.Errorf("args %v", args)
		}
		spoken = append(spoken, text)
		<-ctx.Done()
		cancelled++
		return ctx.Err()
	}}
	defer s.stop()
	var out strings.Builder
	s.say(ctx, "silent")
	for _, cmd := range []string{"/voice status", "/voice nonsense", "/voice"} {
		if !s.submit(ctx, cmd, &out) {
			t.Fatal(cmd)
		}
	}
	if !s.enabled || !strings.Contains(out.String(), "voice is off") || !strings.Contains(out.String(), "use /voice") {
		t.Fatal(out.String())
	}
	if s.submit(ctx, "question", io.Discard) || cancelled != 1 || !strings.Contains(spoken[0], "Voice is on") {
		t.Fatal(spoken)
	}
	s.say(ctx, "answer")
	s.submit(ctx, "/voice off", io.Discard)
	if s.enabled || cancelled != 2 || spoken[1] != "answer" {
		t.Fatal(spoken)
	}
	for _, line := range []string{"/restart", "/exit", "/voice"} {
		s.submit(ctx, "/voice on", io.Discard)
		s.say(ctx, "reply")
		s.submit(ctx, line, io.Discard)
		if s.done != nil {
			t.Fatal(line)
		}
	}
}

func TestCarlSpeechText(t *testing.T) {
	if got := carlSpeechText("Hi\n```go\nfoo\n```\nthere\n~~~\nsecret"); got != "Hi there" {
		t.Fatal(got)
	}
	got := carlSpeechText(strings.Repeat("界", maxSpeechBytes))
	if len(got) > maxSpeechBytes || len(got) < maxSpeechBytes-3 || !utf8.ValidString(got) {
		t.Fatal(len(got))
	}
}

func TestCarlSpeechDispatch(t *testing.T) {
	roleFixture(t, "", 0)
	args := []string{"speak", "--voice", "invalid"}
	if err := runAs("/bin/carl", args); err == nil || !strings.Contains(err.Error(), "unsupported voice") {
		t.Fatal(err)
	}
	t.Setenv("AGENT_BRIDGE_JOB_ID", "tester")
	if err := runAs("carl", args); err == nil || !strings.Contains(err.Error(), "bridge workers cannot launch") {
		t.Fatal(err)
	}
}

func TestCarlSpeechFinalOnly(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	replies := []string{
		`{"message":{"role":"assistant","content":"intermediate","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"missing"}}}]},"done":true}`,
		`{"message":{"role":"assistant","content":"answer"},"done":true}`,
	}
	fakeOllama(t, func(*http.Request) (*http.Response, error) {
		if len(replies) == 0 {
			return harnessResponse(`{"message":{"role":"assistant","thinking":"hidden"},"done":true}`), nil
		}
		reply := replies[0]
		replies = replies[1:]
		return harnessResponse(reply), nil
	})
	var out strings.Builder
	s := harnessSession{Model: "m", Cwd: t.TempDir(), Interactive: true, Role: "epm", ContextLimit: harnessContextLimit, Output: &out}
	for _, want := range []string{"answer", ""} {
		_, err := s.turn(t.Context(), "hello", "http://ollama.test")
		if err != nil || s.replyForSpeech != want || !strings.Contains(out.String(), "answer") {
			t.Fatalf("%v %q %q", err, s.replyForSpeech, out.String())
		}
	}
}

func TestCarlSpeechInteractive(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	in, err := os.Open(lqInput(t, "/voice status\n/voice on\nhello\n/voice off\nagain\n/exit\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	old := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = old }()
	calls := 0
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/tags", "/api/ps":
			return grokResponse(200, `{"models":[{"name":"fixture"}]}`), nil
		case "/api/show":
			return grokResponse(200, `{}`), nil
		case "/api/chat":
			calls++
			return grokResponse(200, `{"message":{"role":"assistant","content":"Hello there!"},"done":true}`), nil
		}
		return grokResponse(404, ""), nil
	})
	var spoken []string
	speech := carlSpeech{play: func(ctx context.Context, text string, args []string) error {
		spoken = append(spoken, text)
		<-ctx.Done()
		return ctx.Err()
	}}
	out, err := lqCapture(t, func() error {
		return runCarlSession("carl", []string{"--model", "fixture", "--cwd", dir}, func() error { return nil }, nil, speech)
	})
	if err != nil || calls != 2 || strings.Count(out, "Hello there!") != 2 || strings.Join(spoken, "|") != "It's Carl. Voice is on.|Hello there!" {
		t.Fatalf("%v %d %q %q", err, calls, out, spoken)
	}
}
