package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func relayIntakeTestMessage(day, sequence, blob string) relayMessage {
	path := "messages/" + day + "-" + sequence + "-termux-pc-request.md"
	return relayMessage{Path: path, From: "termux", To: "pc", Blob: blob,
		URL: "https://github.com/" + relayRepository + "/blob/" + strings.Repeat("a", 40) + "/" + path}
}

func TestRelayIntakeOwnerFirstAndBaseline(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	path, _ := relayIntakePath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var notices, offers []string
	fx := relayIntakeEffects{
		Now:        func() time.Time { return now },
		Notify:     func(id string) error { notices = append(notices, id); return nil },
		Candidates: func() ([]string, error) { return []string{"epm-b", "epm-a"}, nil },
		Offer:      func(id, agent string) error { offers = append(offers, agent); return nil },
		Fallback:   func(string, relayMessage) (string, error) { t.Fatal("unexpected fallback"); return "", nil },
	}
	old := relayIntakeTestMessage("2026-12-06", "01", strings.Repeat("b", 40))
	baseline := relayState{Messages: []relayMessage{old}, LatestInbound: &old}
	if err := relayIntakeTickWith(baseline, nil, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
	newMessage := relayIntakeTestMessage("2026-12-07", "01", strings.Repeat("c", 40))
	current := relayState{Messages: []relayMessage{newMessage, old}, LatestInbound: &newMessage}
	if err := relayIntakeTickWith(current, &baseline, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
	if len(notices) != 1 || notices[0] != "2026-12-07-01" || len(offers) != 0 {
		t.Fatalf("notices %v offers %v", notices, offers)
	}
	// An edited blob at the same path must not create a second ticket.
	current.Messages[0].Blob = strings.Repeat("d", 40)
	if err := relayIntakeTickWith(current, &baseline, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
	now = now.Add(5 * time.Minute)
	if err := relayIntakeTickWith(current, &baseline, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
	if len(offers) != 1 || offers[0] != "epm-a" {
		t.Fatalf("unexpected first offer %v", offers)
	}
	state, err := relayIntakeRead(path)
	if err != nil || len(state.Tickets) != 1 || state.Tickets[0].Message.Blob != newMessage.Blob {
		t.Fatalf("durable original reference %+v: %v", state, err)
	}
}

func TestRelayIntakeTakePassAndExhaustion(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	path, _ := relayIntakePath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var offered []string
	fallbacks := 0
	failFallback := true
	fx := relayIntakeEffects{
		Now: func() time.Time { return now }, Notify: func(string) error { return nil },
		Candidates: func() ([]string, error) { return []string{"epm-2", "epm-1"}, nil },
		Offer:      func(_ string, agent string) error { offered = append(offered, agent); return nil },
		Fallback: func(_ string, m relayMessage) (string, error) {
			fallbacks++
			if m.Blob == "" {
				t.Fatal("lost immutable message")
			}
			if failFallback {
				return "", errors.New("launcher unavailable")
			}
			return "job-1", nil
		},
	}
	old := relayIntakeTestMessage("2026-12-06", "01", strings.Repeat("b", 40))
	newMessage := relayIntakeTestMessage("2026-12-07", "01", strings.Repeat("c", 40))
	last := now
	previous := relayState{Messages: []relayMessage{old}, LatestInbound: &old, LastSuccess: &last}
	current := relayState{Messages: []relayMessage{newMessage}, LatestInbound: &newMessage}
	if err := relayIntakeTickWith(current, &previous, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"take", "2026-12-07-01", "fake"}, {"pass", "2026-12-07-01", "epm-1"}} {
		if err := relayIntakeCommand(args, io.Discard); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if err := relayIntakeCommand([]string{"pass", "2026-12-07-01"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := relayIntakeTickWith(current, &previous, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
	if len(offered) != 1 || offered[0] != "epm-1" {
		t.Fatal(offered)
	}
	if err := relayIntakeCommand([]string{"take", "2026-12-07-01", "epm-2"}, io.Discard); err == nil {
		t.Fatal("wrong recipient claimed")
	}
	if err := relayIntakeCommand([]string{"pass", "2026-12-07-01", "epm-1"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := relayIntakeTickWith(current, &previous, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
	if len(offered) != 2 || offered[1] != "epm-2" {
		t.Fatal(offered)
	}
	if err := relayIntakeCommand([]string{"pass", "2026-12-07-01", "epm-2"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := relayIntakeTickWith(current, &previous, &output, fx); err != nil {
		t.Fatal(err)
	}
	if fallbacks != 1 || !strings.Contains(output.String(), "launcher unavailable") {
		t.Fatalf("fallbacks %d output %s", fallbacks, output.String())
	}
	if err := relayIntakeTickWith(current, &previous, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
	if fallbacks != 2 {
		t.Fatal("pending fallback was not retried")
	}
	failFallback = false
	if err := relayIntakeTickWith(current, &previous, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
	if fallbacks != 3 {
		t.Fatal("pending fallback not completed")
	}
	if err := relayIntakeTickWith(current, &previous, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
	if fallbacks != 3 {
		t.Fatal("fallback duplicated after receipt")
	}
	if err := relayIntakeCommand([]string{"take", "2026-12-07-01"}, io.Discard); err == nil {
		t.Fatal("owner claimed after offer")
	}
	var inbox bytes.Buffer
	if err := relayIntakeCommand([]string{"inbox"}, &inbox); err != nil || !strings.Contains(inbox.String(), `"job_id":"job-1"`) {
		t.Fatalf("inbox %s: %v", inbox.String(), err)
	}
}

func TestRelayIntakeOwnerTakePreventsDelivery(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	path, _ := relayIntakePath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m := relayIntakeTestMessage("2026-12-07", "01", strings.Repeat("c", 40))
	previous := relayState{LastSuccess: &now}
	fx := relayIntakeEffects{Now: func() time.Time { return now }, Notify: func(string) error { return nil }, Candidates: func() ([]string, error) { t.Fatal("candidate lookup after owner take"); return nil, nil }}
	if err := relayIntakeTickWith(relayState{Messages: []relayMessage{m}, LatestInbound: &m}, &previous, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
	if err := relayIntakeCommand([]string{"take", "2026-12-07-01"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := relayIntakeCommand([]string{"take", "2026-12-07-01"}, io.Discard); err == nil {
		t.Fatal("double claim")
	}
	now = now.Add(10 * time.Minute)
	if err := relayIntakeTickWith(relayState{Messages: []relayMessage{m}}, &previous, io.Discard, fx); err != nil {
		t.Fatal(err)
	}
}
