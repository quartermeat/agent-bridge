package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptainStreamAppendRotateAndFailure(t *testing.T) {
	dir := t.TempDir()
	if err := captainStreamWrite(dir, 2, "log", "hello"); err != nil {
		t.Fatal(err)
	}
	lines := captainReadLines(captainFeedPath(dir))
	if len(lines) != 1 {
		t.Fatal(lines)
	}
	var event captainEvent
	if err := json.Unmarshal([]byte(lines[0]), &event); err != nil {
		t.Fatal(err)
	}
	if event.V != 1 || event.Turn != 2 || event.Kind != "log" || event.Text != "hello" || event.TS == "" {
		t.Fatal(event)
	}
	if err := os.WriteFile(captainFeedPath(dir), []byte(strings.Repeat("x", captainFeedLimit)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := captainStreamWrite(dir, 3, "turn_start", "start"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(captainFeedPath(dir) + ".1"); err != nil {
		t.Fatal(err)
	}
	if got := captainStreamTurn(dir); got != 3 {
		t.Fatal(got)
	}
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := captainStreamWrite(blocked, 1, "log", "hi"); err == nil {
		t.Fatal("expected write error")
	}
	// The wrapper reports and absorbs feed failures.
	captainStreamEmit(blocked, 1, "log", "hi")
}
