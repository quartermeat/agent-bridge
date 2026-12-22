package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCarlHelp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	var output strings.Builder
	printCarlHelp(&output)
	if strings.Contains(output.String(), "shell") {
		t.Fatal(output.String())
	}
	for _, name := range []string{"carl", "carl-crew"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	in, err := os.Open(lqInput(t, " /  \n/help\n/context 8192\n/models\n/clear\n/helpful\n/tmp/foo\n/exit\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	old := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = old }()
	var prompts []string
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/tags", "/api/ps":
			return grokResponse(200, `{"models":[{"name":"fixture"}]}`), nil
		case "/api/show":
			return grokResponse(200, `{}`), nil
		case "/api/chat":
			var req struct{ Messages []harnessMessage }
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				return nil, err
			}
			prompts = append(prompts, req.Messages[len(req.Messages)-1].Content)
			return grokResponse(200, `{"message":{"role":"assistant","content":"ok"},"done":true}`), nil
		default:
			t.Errorf("unexpected %s", r.URL.Path)
			return grokResponse(404, ""), nil
		}
	})
	out, err := lqCapture(t, func() error {
		return runLocalHarness("carl", []string{"--model", "fixture", "--cwd", dir}, func() error { return nil })
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Log(out)
	if strings.Join(prompts, ",") != "/helpful,/tmp/foo" {
		t.Fatalf("model received %q", prompts)
	}
	for _, s := range []string{"Carl chat commands", "/help", "/models", "/model NAME", "/context N|auto", "/timer DURATION", "/clear", "Leave Carl", "carl audit", "carl perf", "carl attention", "carl system-check", "carl desktop", "carl gui", "carl-crew status", "carl-crew watch", "carl-crew ask TEXT", "carl-crew order TEXT", "carl-crew read ID"} {
		if strings.Count(out, s) != 2 {
			t.Errorf("unexpected count of %q in %s", s, out)
		}
	}
	if !strings.Contains(out, "context cap 8192 tokens") || !strings.Contains(out, "* fixture") {
		t.Error(out)
	}
}
