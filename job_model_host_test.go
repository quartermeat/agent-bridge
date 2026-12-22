package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestJobModelHost(t *testing.T) {
	const mapping = `{"example:latest":{"port":11439,"context_limit":8192}}`
	for _, tt := range []struct {
		name, config, env, want string
		context                 int
		fail                    bool
	}{
		{"no config", "", "", "http://127.0.0.1:11434", 0, false},
		{"exact", mapping, "", "http://127.0.0.1:11439", 8192, false},
		{"different tag", `{"example":{"port":11439}}`, "", "http://127.0.0.1:11434", 0, false},
		{"auto context", `{"example:latest":{"port":11439}}`, "", "http://127.0.0.1:11439", 0, false},
		{"override", mapping, "localhost:1234", "http://localhost:1234", 0, false},
		{"invalid override", mapping, "ftp://localhost:1234", "", 0, true},
		{"malformed", "{", "", "", 0, true},
		{"remote", `{"example:latest":{"port":"example.org:80"}}`, "", "", 0, true},
		{"missing port", `{"example:latest":{}}`, "", "", 0, true},
		{"large port", `{"example:latest":{"port":65536}}`, "", "", 0, true},
		{"small limit", `{"example:latest":{"port":11439,"context_limit":0}}`, "", "", 0, true},
		{"large limit", `{"example:latest":{"port":11439,"context_limit":262145}}`, "", "", 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("OLLAMA_HOST", tt.env)
			if tt.config != "" {
				dir := filepath.Join(home, ".config", "agent-bridge")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "model-hosts.json"), []byte(tt.config), 0600); err != nil {
					t.Fatal(err)
				}
			}
			base, limit, err := jobModelHost("example:latest")
			if (err != nil) != tt.fail || base != tt.want || limit != tt.context {
				t.Fatalf("got %q, %d, %v", base, limit, err)
			}
		})
	}
}

func TestRunOllamaJobModelHost(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AGENT_BRIDGE_STATE_DIR", home)
	t.Setenv("OLLAMA_HOST", "")
	dir := filepath.Join(home, ".config", "agent-bridge")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "model-hosts.json"), []byte(`{"example:latest":{"port":11439,"context_limit":8192}}`), 0600); err != nil {
		t.Fatal(err)
	}
	fakeOllama(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "127.0.0.1:11439" {
			t.Fatalf("unexpected host %v", r.URL)
		}
		if r.URL.Path == "/api/show" {
			return grokResponse(200, `{}`), nil
		}
		var request struct {
			Model   string
			Options struct {
				Context int `json:"num_ctx"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Model != "example:latest" || request.Options.Context != 8192 {
			t.Fatalf("request %+v, %v", request, err)
		}
		return grokResponse(200, `{"message":{"role":"assistant","content":"ok"},"done":true}`), nil
	})
	jobDir := filepath.Join(home, "jobs", "test-model")
	if err := os.MkdirAll(jobDir, 0700); err != nil {
		t.Fatal(err)
	}
	j := Job{ID: "test-model", Agent: "carl", Role: "coder", Model: "example:latest", Cwd: home, Sandbox: "read-only", TimeLimit: "10s", ResultPath: filepath.Join(jobDir, "result.txt")}
	if err := runOllamaJob(&j, []byte("work"), io.Discard, io.Discard); err != nil || j.Status != "completed" {
		t.Fatalf("status %s, %v %s", j.Status, err, j.Error)
	}
}
