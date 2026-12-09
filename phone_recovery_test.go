package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPhoneReaderSeparatesHistoryAndPending(t *testing.T) {
	root := relayTestDirectory(t)
	missing, err := readPhoneViews()
	if err != nil || missing.summary() != "Recent inbound relay messages: unavailable. Pending relay intake: unavailable. Pending phone pipe messages: 0." {
		t.Fatalf("%s %v", missing.summary(), err)
	}
	status := relayState{Total: 90}
	intake := relayIntakeState{Version: 1}
	for n := 1; n <= 80; n++ {
		m := relayIntakeTestMessage("2026-01-01", fmt.Sprintf("%02d", n), strings.Repeat("b", 40))
		id := relayIntakeID(m)
		if id == "" {
			t.Fatal("invalid fixture")
		}
		if n > 17 {
			status.Messages = append(status.Messages, m)
		}
		switch n {
		case 1, 80:
			intake.Tickets = append(intake.Tickets, relayIntakeTicket{ID: id, Message: m, State: "received"})
		case 3:
			intake.Tickets = append(intake.Tickets, relayIntakeTicket{ID: id, Message: m, State: "completed"})
		default:
			intake.Baseline = append(intake.Baseline, id)
		}
	}
	outbound := status.Messages[0]
	outbound.From = "pc"
	outbound.To = "termux"
	status.Messages = append(status.Messages, outbound)
	path, _ := relayStatePath()
	if err := saveRelayState(path, status); err != nil {
		t.Fatal(err)
	}
	v, err := readPhoneViews()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v.Relay["pending_count"]; ok {
		t.Fatal("missing intake reported as known")
	}
	intakePath, _ := relayIntakePath()
	if err := relayIntakeSave(intakePath, intake); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "pipe"), 0700); err != nil {
		t.Fatal(err)
	}
	message := pipeMessage{ID: pipeTestID, From: "termux-worker", Body: "private text"}
	if err := pipeSave(filepath.Join(root, "pipe"), pipeState{Dedupe: map[string]pipeDedupe{}, Rates: map[string][]int64{}, Peers: map[string]*pipeQueues{"phone": {Inbound: []pipeMessage{message}}, "other": {Inbound: []pipeMessage{message}}}}); err != nil {
		t.Fatal(err)
	}
	v, err = readPhoneViews()
	if err != nil {
		t.Fatal(err)
	}
	r := v.Relay
	if r["pending_count"] != 2 || r["recent_count"] != 63 || len(r["recent_ids"].([]string)) != 20 || v.Pipe["pending_count"] != 1 {
		t.Fatalf("unexpected view %+v", v)
	}
}

func TestPhoneInterruptedChildRecovery(t *testing.T) {
	for _, status := range []string{"starting", "running"} {
		t.Run(status, func(t *testing.T) {
			state := pipeTestState(t)
			parent := Job{ID: phoneJobPrefix + pipeTestID, Cwd: state, TimeLimit: "2s"}
			id := phoneCoderChildPrefix + pipeTestID
			child, err := ensurePhoneCoder(&parent, id)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sleep", "30")
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
			child.WorkerPID, child.WorkerStart = os.Getpid(), "obsolete"
			child.CodexPID, child.CodexStart = cmd.Process.Pid, processStart(cmd.Process.Pid)
			if child.CodexStart == "" {
				t.Fatal("provider identity absent")
			}
			if status == "starting" {
				child.CodexStart = "obsolete"
			}
			child.Status = status
			if err := writeJob(child); err != nil {
				t.Fatal(err)
			}
			if phoneNeedsResume(child) {
				t.Fatal("stale child relaunched")
			}
			for i := 0; i < 2; i++ {
				progress := phoneProgress{}
				err := supervisePhoneCoder(&parent, &progress, func(stage string) { t.Fatalf("unexpected fresh stage %s", stage) })
				if err == nil || progress.ChildStatus != "interrupted" || progress.ChildJob != id {
					t.Fatalf("recovery %d: %+v %v", i, progress, err)
				}
			}
			recovered, err := readJob(id)
			if err != nil || recovered.Status != "failed" || recovered.Error != "coder_interrupted" {
				t.Fatalf("registry %+v %v", recovered, err)
			}
			if status == "running" {
				done := make(chan error, 1)
				go func() { done <- cmd.Wait() }()
				select {
				case err := <-done:
					if err == nil {
						t.Fatal("orphan succeeded")
					}
				case <-time.After(time.Second):
					t.Fatal("orphan survived")
				}
			} else if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
				t.Fatal("mismatched provider signaled", err)
			}
		})
	}
}

func TestPhoneFinalReplayUsesStoredBytes(t *testing.T) {
	root := pipeTestState(t)
	j := Job{ID: phoneJobPrefix + pipeTestID, PhoneProfile: phoneRelayReaderProfile, Agent: "carl", Role: "epm", Sandbox: "read-only", Cwd: root}
	dir, _ := jobDir(j.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	j.ResultPath = filepath.Join(dir, "result.txt")
	p := phoneProgress{ParentJob: j.ID, Profile: j.PhoneProfile, Stage: "final", Status: "completed", Verified: true, View: phoneViews{Relay: map[string]any{"recent_count": 1}, Pipe: map[string]any{"pending_count": 2}}}
	if err := authSave(dir, "phone-final.json", p); err != nil {
		t.Fatal(err)
	}
	if code := sendPhoneProgress(p); code != "" {
		t.Fatal(code)
	}
	var log bytes.Buffer
	if err := runConfinedPhoneJob(&j, j.PhoneProfile, &log); err != nil {
		t.Fatal(err)
	}
	if j.Status != "completed" {
		t.Fatal(j.Status)
	}
	// A rejected enqueue is reflected in the worker exit, event and local result.
	p.Summary = "changed"
	raw, _ := json.Marshal(p)
	log.Reset()
	err := finishPhoneProgress(&j, &log, raw)
	result, readErr := os.ReadFile(j.ResultPath)
	if err == nil || readErr != nil || j.Status != "failed" || !bytes.Contains(log.Bytes(), []byte("delivery_failed")) || !bytes.Equal(log.Bytes(), result) {
		t.Fatalf("delivery failure %v %s", err, result)
	}
}

func TestPhoneExtractsFinalChildResult(t *testing.T) {
	dir := t.TempDir()
	j := Job{EventsPath: filepath.Join(dir, "events"), ResultPath: filepath.Join(dir, "result")}
	events := `{"type":"item.completed","item":{"type":"agent_message","text":"first"}}
{"type":"item.completed","item":{"type":"agent_message","text":"actual final"}}
`
	if err := os.WriteFile(j.EventsPath, []byte(events), 0600); err != nil {
		t.Fatal(err)
	}
	if err := extractPhoneCoderResult(j); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(j.ResultPath)
	if err != nil || string(data) != "actual final" {
		t.Fatalf("%q %v", data, err)
	}
}
