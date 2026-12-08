package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRelayPollPinsFiltersAndBounds(t *testing.T) {
	sha := strings.Repeat("a", 40)
	type entry struct{ Path, Type, Mode, SHA string }
	var entries []entry
	add := func(path, mode string) { entries = append(entries, entry{path, "blob", mode, sha}) }
	add("messages/2026-12-01-01-termux-pc-test.md", "100644")
	for i := 0; i < 90; i++ {
		add(fmt.Sprintf("messages/2026-12-02-%02d-pc-termux-status.md", i), "100644")
	}
	add("messages/2026-12-31-01-termux-pc-link.md", "120000")
	add("messages/2026-13-01-02-termux-pc-date.md", "100644")
	add("messages/untrusted\ntext.md", "100644")
	add("handoffs/2026-12-31-01-termux-pc-no.md", "100644")
	tree, _ := json.Marshal(map[string]any{"tree": entries, "truncated": false})
	s, err := pollRelay(context.Background(), relayState{}, func(ctx context.Context, endpoint string) ([]byte, error) {
		switch endpoint {
		case "":
			return []byte(testRelayMetadata), nil
		case "git/ref/heads/main":
			return []byte(`{"object":{"sha":"` + sha + `"}}`), nil
		case "git/trees/" + sha + "?recursive=1":
			return tree, nil
		default:
			t.Fatalf("unexpected endpoint %q", endpoint)
			return nil, nil
		}
	})
	if err != nil || s.Total != 91 || len(s.Messages) != 64 || s.Messages[0].From != "pc" || s.LatestInbound == nil || s.LatestInbound.URL != "https://github.com/"+relayRepository+"/blob/"+sha+"/messages/2026-12-01-01-termux-pc-test.md" {
		t.Fatalf("relay summary %d, inbound %+v, error %v", s.Total, s.LatestInbound, err)
	}
}

func TestRelayConcurrentSyncAndFailureRecovery(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", dir)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("TEST_RELAY", dir)
	const sha = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	fake := `#!/bin/sh
[ "$1 $2 $3 $4 $5" = "api --hostname github.com --method GET" ] || exit 2
case "$6" in
repos/quartermeat/agent-relay) echo '` + testRelayMetadata + `';;
repos/quartermeat/agent-relay/git/ref/heads/main)
 if [ -f "$TEST_RELAY/fail" ]; then echo '{"object":{"sha":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}'; else echo '{"object":{"sha":"` + sha + `"}}'; fi;;
repos/quartermeat/agent-relay/git/trees/` + sha + `\?recursive=1)
 echo tree >> "$TEST_RELAY/log"
 echo '{"truncated":false,"tree":[{"path":"messages/2026-12-01-01-termux-pc-private-topic.md","type":"blob","mode":"100644","sha":"` + sha + `"}]}';;
repos/quartermeat/agent-relay/git/trees/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\?recursive=1) echo '{"truncated":true,"tree":[]}';;
*) exit 3;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { results <- relayCommand([]string{"sync"}, io.Discard) }()
	}
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	log, err := os.ReadFile(filepath.Join(dir, "log"))
	if err != nil || string(log) != "tree\n" {
		t.Fatalf("tree reads %q: %v", log, err)
	}
	path, _ := relayStatePath()
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("private state %v: %v", st, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fail"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := relayCommand([]string{"sync"}, io.Discard); err == nil {
		t.Fatal("incomplete tree succeeded")
	}
	var out bytes.Buffer
	if err := relayCommand([]string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	var s relayState
	if err := json.Unmarshal(out.Bytes(), &s); err != nil || s.Commit != sha || s.Error == "" || s.LastSuccess == nil || s.LatestInbound == nil || s.Total != 1 {
		t.Fatalf("failed poll lost state %+v: %v", s, err)
	}
	ref, _ := relayAttentionReferences()
	if ref == nil || ref.Blob != sha || ref.ID != "2026-12-01-01" {
		t.Fatalf("Carl reference %+v", ref)
	}
	b, _ := json.Marshal(ref)
	if bytes.Contains(b, []byte("private-topic")) {
		t.Fatal("topic leaked into supervision context")
	}
	now := time.Now()
	report, err := collectCarlAttention(context.Background(), attentionDeps{Now: func() time.Time { return now }, Latest: func() (Snapshot, error) { return Snapshot{SampledAt: now}, nil }, HostLatest: func() (systemCheckRecord, error) { return systemCheckRecord{Time: now, Result: "ok"}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(report)
	messages := attentionRequestMessages([]harnessMessage{{Role: "system", Content: "test"}}, string(b))
	prompt := messages[0].Content
	if !strings.Contains(prompt, `"latest_termux_to_pc":{"id":"2026-12-01-01"`) || !strings.Contains(prompt, path) || !strings.Contains(prompt, "agent-bridge relay status") || strings.Contains(prompt, "private-topic") {
		t.Fatal("incorrect model-visible relay reference")
	}
	call := harnessCall{}
	call.Function.Name = "read_file"
	call.Function.Arguments, _ = json.Marshal(map[string]string{"path": ref.StatusFile, "line_start": "1", "line_end": "24"})
	got := (&harnessSession{Cwd: dir, Role: "epm", Interactive: true}).executeTool(context.Background(), call)
	if !strings.Contains(got, s.LatestInbound.URL) {
		t.Fatal("Carl read_file could not resolve the latest immutable URL")
	}
	if err := os.Remove(filepath.Join(dir, "fail")); err != nil {
		t.Fatal(err)
	}
	if err := relayCommand([]string{"sync"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	s, err = readRelayState(path)
	if err != nil || s.Error != "" || s.Total != 1 {
		t.Fatalf("recovery %+v: %v", s, err)
	}
}
