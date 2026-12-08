package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testRelayMetadata = `{"full_name":"quartermeat/agent-relay","private":true,"visibility":"private"}`

func sampleRelayShared() relayShared {
	return relayShared{1, "request-1", []relayTask{
		{"pc-dec07-carl", "done", "Carl EPM", "job-1", "answer"},
		{"pc-dec07-pairing", "blocked", "Transport EPM", "", "pending transfer"},
		{"pc-dec07-status", "sent", "Status EPM", "", ""},
	}}
}

func TestRelaySharedPinnedReadAndPrivacy(t *testing.T) {
	sha := strings.Repeat("a", 40)
	blobSHA := strings.Repeat("b", 40)
	now := time.Now()
	legacy := relayState{Commit: sha, LastSuccess: &now}
	content, _ := json.Marshal(sampleRelayShared())
	metadata := testRelayMetadata
	tree, _ := json.Marshal(map[string]any{"truncated": false, "tree": []any{map[string]string{"mode": "100644", "type": "blob", "path": relaySharedPath, "sha": blobSHA}}})
	fetch := func(_ context.Context, ep string) ([]byte, error) {
		switch ep {
		case "":
			return []byte(metadata), nil
		case "git/ref/heads/main":
			return []byte(`{"object":{"sha":"` + sha + `"}}`), nil
		case "git/trees/" + sha + "?recursive=1":
			return tree, nil
		case "git/blobs/" + blobSHA:
			return json.Marshal(map[string]any{"sha": blobSHA, "encoding": "base64", "size": len(content), "content": content})
		}
		return nil, errors.New("unexpected endpoint")
	}
	next, err := pollRelay(context.Background(), legacy, fetch)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(next.Shared)
	if !bytes.Equal(got, content) || !strings.HasSuffix(next.SharedURL, "/blob/"+sha+"/"+relaySharedPath) {
		t.Fatal("shared content differs from pinned phone view")
	}
	// Exercise Carl's actual read_file entry point and his automatic context independently.
	dir := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", dir)
	path, _ := relayStatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := saveRelayState(path, next); err != nil {
		t.Fatal(err)
	}
	report, err := collectCarlAttention(context.Background(), attentionDeps{Now: func() time.Time { return now }, Latest: func() (Snapshot, error) { return Snapshot{SampledAt: now}, nil }, HostLatest: func() (systemCheckRecord, error) { return systemCheckRecord{Time: now, Result: "ok"}, nil }})
	if err != nil || report.SharedRelayStatusFile != path {
		t.Fatal("missing Carl status path", err)
	}
	prompt, _ := json.Marshal(report)
	if bytes.Contains(prompt, []byte("pending transfer")) {
		t.Fatal("relay result entered automatic context")
	}
	call := harnessCall{}
	call.Function.Name = "read_file"
	call.Function.Arguments, _ = json.Marshal(map[string]string{"path": path, "line_start": "1", "line_end": "60"})
	view := (&harnessSession{Cwd: dir, Role: "epm", Interactive: true}).executeTool(context.Background(), call)
	if !strings.Contains(view, "pending transfer") || !strings.Contains(view, next.Shared.RequestID) {
		t.Fatal("Carl readback missing shared task")
	}
	next.LastSuccess = &now
	for _, meta := range []string{`{"private":false,"visibility":"public"}`, "{}", strings.Replace(testRelayMetadata, "private\"", "internal\"", 1)} {
		metadata = meta
		prev, err := pollRelay(context.Background(), next, fetch)
		if err == nil || prev.SharedURL != next.SharedURL {
			t.Fatal("privacy change escaped detection on unchanged commit")
		}
	}
	metadata = testRelayMetadata
	content = []byte(`{"version":2}`)
	if _, err := pollRelay(context.Background(), legacy, fetch); err == nil {
		t.Fatal("invalid schema accepted")
	}
}

func TestRelayClaimReplay(t *testing.T) {
	r := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", r)
	path, _ := relayStatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	shared := sampleRelayShared()
	if err := saveRelayState(path, relayState{Shared: &shared}); err != nil {
		t.Fatal(err)
	}
	dir, _ := jobDir("job-2")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeJob(Job{ID: "job-2", Name: "pc-dec07-status", Role: "epm"}); err != nil {
		t.Fatal(err)
	}
	args := []string{"claim", shared.RequestID, "pc-dec07-status"}
	issued := make(chan string, 4)
	for i := 0; i < 4; i++ {
		go func() {
			var out bytes.Buffer
			if err := relayCommand(args, &out); err != nil {
				issued <- err.Error()
			} else {
				issued <- out.String()
			}
		}()
	}
	var expected string
	for i := 0; i < 4; i++ {
		v := <-issued
		if !strings.Contains(v, `"job_id":"job-2"`) || (i > 0 && v != expected) {
			t.Fatal(v)
		}
		expected = v
	}
	if err := os.Remove(filepath.Join(dir, "job.json")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := relayCommand(args, &out); err != nil || out.String() != expected {
		t.Fatal("archived claim lost", err)
	}
	shared.Tasks[2].JobID = "different"
	shared.Tasks[2].State = "picked_up"
	if err := saveRelayState(path, relayState{Shared: &shared}); err != nil {
		t.Fatal(err)
	}
	if err := relayCommand(args, io.Discard); err == nil {
		t.Fatal("changed identity accepted")
	}
	for _, a := range [][]string{{"claim", "wrong", args[2]}, {"claim", args[1], "unknown"}} {
		if relayCommand(a, io.Discard) == nil {
			t.Fatal("unexpected claim")
		}
	}
}
