package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func relayIntakeTestMessage(day, sequence, blob string) relayMessage {
	path := "messages/" + day + "-" + sequence + "-termux-pc-request.md"
	return relayMessage{Path: path, From: "termux", To: "pc", Blob: blob, URL: "https://github.com/" + relayRepository + "/blob/" + strings.Repeat("a", 40) + "/" + path}
}
func relayTestDirectory(t *testing.T) string {
	t.Helper()
	root := pipeTestState(t)
	if err := os.MkdirAll(filepath.Join(root, "relay"), 0700); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRelayIntakeMigration(t *testing.T) {
	for _, old := range []string{"notify_pending", "owner_wait", "offer_pending", "offered", "fallback_pending"} {
		t.Run(old, func(t *testing.T) {
			root := relayTestDirectory(t)
			m := relayTestBlob(t, "Please launch Carl for this task.")
			path, _ := relayIntakePath()
			id := relayIntakeID(m)
			state := relayIntakeState{Version: 1, Tickets: []relayIntakeTicket{{ID: id, Message: m, State: old, Agent: "old-epm"}}}
			if err := relayIntakeSave(path, state); err != nil {
				t.Fatal(err)
			}
			if err := relayCommand([]string{"take", id, "old-epm"}, io.Discard); err == nil {
				t.Fatal("old offer accepted")
			}
			if err := relayCommand([]string{"take", id}, io.Discard); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if err := relayIntakeTick(relayState{Messages: []relayMessage{m}}, nil, io.Discard); err != nil {
					t.Fatal(err)
				}
			}
			state, err := relayIntakeRead(path)
			if err != nil {
				t.Fatal(err)
			}
			ticket := state.Tickets[0]
			if ticket.State != "completed" || ticket.OwnerReview != "take" || ticket.Receipt == nil || ticket.Receipt.Reason != "unsigned" || ticket.Receipt.SourceID != id || ticket.JobID != "" || ticket.Agent != "" {
				t.Fatalf("bad migration %+v", ticket)
			}
			out, err := pipeTestServe(t, "phone", `{"v":1,"op":"recv","max":50}`)
			if err != nil || len(out["messages"].([]any)) != 1 {
				t.Fatal("missing or duplicate return receipt", out, err)
			}
			if _, err := os.Stat(filepath.Join(root, "jobs")); !os.IsNotExist(err) {
				t.Fatal("unsigned launch created jobs", err)
			}
		})
	}
}
func TestRelayIntakeBaselineAndInformation(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	relayTestDirectory(t)
	m := relayTestBlob(t, "Status: the PC can run Carl again.")
	old := relayIntakeTestMessage("2026-12-06", "01", strings.Repeat("b", 40))
	now := time.Now()
	baseline := relayState{Messages: []relayMessage{old}, LatestInbound: &old, LastSuccess: &now}
	if err := relayIntakeTick(baseline, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := relayIntakeTick(relayState{Messages: []relayMessage{old, m}}, &baseline, io.Discard); err != nil {
		t.Fatal(err)
	}
	path, _ := relayIntakePath()
	state, err := relayIntakeRead(path)
	if err != nil || len(state.Tickets) != 1 || state.Tickets[0].Message.Blob != m.Blob || state.Tickets[0].State != "informational" {
		t.Fatal(state, err)
	}
	var out bytes.Buffer
	if err := relayIntakeCommand([]string{"inbox"}, &out); err != nil || !strings.Contains(out.String(), m.Blob) {
		t.Fatal(out.String(), err)
	}
	wire, err := pipeTestServe(t, "phone", `{"v":1,"op":"recv","max":50}`)
	if err != nil || len(wire["messages"].([]any)) != 0 {
		t.Fatal("informational feedback loop", wire, err)
	}
}
