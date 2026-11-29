package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGameNotesFilterCapAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "notes.md")
	if err := captainNote(path, "progress", "Water x2"); err != nil {
		t.Fatal(err)
	}
	if err := captainNote(path, "progress", "ore x1"); err != nil {
		t.Fatal(err)
	}
	if err := captainNote(path, "progress", "WATER x3"); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("notes perms %v %v", st, err)
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil || dir.Mode().Perm() != 0700 {
		t.Fatalf("directory perms %v %v", dir, err)
	}
	got, err := readGameNotes(path, "wAtEr", 1, gameNotesMaxBytes)
	if err != nil || !strings.Contains(got, "WATER x3") || strings.Contains(got, "Water x2") || strings.Contains(got, "ore x1") {
		t.Fatalf("filtered %q %v", got, err)
	}
	long := strings.Repeat("a", 20<<10)
	if err := os.WriteFile(path, []byte(long+"\nnewest\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = readGameNotes(path, "", 0, gameNotesMaxBytes)
	if err != nil || len(got) > gameNotesMaxBytes || !strings.HasSuffix(got, "newest") {
		t.Fatalf("capped %d %v", len(got), err)
	}
	result := gameNotesCall(path, json.RawMessage(`{"query":"NEWEST"}`))
	if result["isError"] != false || result["content"].([]any)[0].(map[string]string)["text"] != "newest" {
		t.Fatalf("tool %#v", result)
	}
}
