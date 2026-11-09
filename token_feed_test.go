package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTokenFeedCountsSessionGrowthOnceAcrossRestart(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	f, err := loadTokenFeed()
	if err != nil {
		t.Fatal(err)
	}
	s := Snapshot{Agents: []AgentUsage{
		{Provider: "claude", SessionID: "claude-one", UsageKnown: true, Usage: TokenUsage{Input: 100, CacheRead: 80, Output: 20}},
		{Provider: "codex", SessionID: "codex-one", UsageKnown: true, Usage: TokenUsage{Input: 30, Output: 4}},
	}}
	f.addSnapshot(s)
	f.addSnapshot(s)
	if f.Claude != 120 || f.Codex != 34 {
		t.Fatalf("duplicate or missing tokens: %+v", f)
	}
	if err := f.publish(time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(os.Getenv("AGENT_BRIDGE_STATE_DIR"), "token-feed.tsv"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("feed permissions: %v, %v", info, err)
	}
	restarted, err := loadTokenFeed()
	if err != nil {
		t.Fatal(err)
	}
	s.Agents[0].Usage.Input = 105
	s.Agents[1].Usage.Output = 10
	restarted.addSnapshot(s)
	if restarted.Claude != 125 || restarted.Codex != 40 {
		t.Fatalf("growth after restart: %+v", restarted)
	}
	// A stale or truncated session total must not subtract or recount tokens.
	s.Agents[0].Usage.Input = 1
	restarted.addSnapshot(s)
	if restarted.Claude != 125 {
		t.Fatalf("regressed session total changed feed: %+v", restarted)
	}
}

func TestTokenFeedCountsCarlAsLocal(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	f, err := loadTokenFeed()
	if err != nil {
		t.Fatal(err)
	}
	s := Snapshot{Agents: []AgentUsage{
		{Provider: "carl", SessionID: "carl-one", UsageKnown: true, Usage: TokenUsage{Input: 10, Output: 2}},
		{Provider: "local", SessionID: "local-one", UsageKnown: true, Usage: TokenUsage{Input: 3}},
		{Provider: "claude", SessionID: "claude-one", UsageKnown: true, Usage: TokenUsage{Input: 4}},
		{Provider: "codex", SessionID: "codex-one", UsageKnown: true, Usage: TokenUsage{Output: 6}},
		{Provider: "other", SessionID: "other-one", UsageKnown: true, Usage: TokenUsage{Input: 99}},
	}}
	f.addSnapshot(s)
	f.addSnapshot(s)
	if f.Local != 15 || f.Claude != 4 || f.Codex != 6 || f.Sessions["local\tcarl-one"] != 12 || len(f.Sessions) != 4 {
		t.Fatalf("first and repeated samples: %+v", f)
	}
	if err := f.publish(time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(os.Getenv("AGENT_BRIDGE_STATE_DIR"), "token-feed.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "\tcarl\t") || strings.Contains(string(b), "\ncarl\t") || !strings.Contains(string(b), "session\tlocal\tcarl-one\t12\n") {
		t.Fatalf("unexpected Carl feed rows: %s", b)
	}
}

func TestTokenFeedLocalToCarlKeepsSessionCursor(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	f, err := loadTokenFeed()
	if err != nil {
		t.Fatal(err)
	}
	s := Snapshot{Agents: []AgentUsage{{Provider: "local", SessionID: "same-session", UsageKnown: true, Usage: TokenUsage{Input: 8, Output: 2}}}}
	f.addSnapshot(s)
	if err := f.publish(time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	f, err = loadTokenFeed()
	if err != nil {
		t.Fatal(err)
	}
	s.Agents[0].Provider = "carl"
	f.addSnapshot(s)
	if f.Local != 10 || f.Sessions["local\tsame-session"] != 10 || len(f.Sessions) != 1 {
		t.Fatalf("relabel counted tokens again: %+v", f)
	}
	s.Agents[0].Usage.Output = 5
	f.addSnapshot(s)
	f.addSnapshot(s)
	if f.Local != 13 || f.Sessions["local\tsame-session"] != 13 || len(f.Sessions) != 1 {
		t.Fatalf("growth after relabel: %+v", f)
	}
}
