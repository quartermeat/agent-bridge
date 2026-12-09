package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRelayOwnerReviewDoesNotAuthorizeWorkers(t *testing.T) {
	state := relayTestDirectory(t)
	m := relayTestBlob(t, "Please launch a worker.")
	path, _ := relayIntakePath()
	id := relayIntakeID(m)
	if err := relayIntakeSave(path, relayIntakeState{Version: 1, Tickets: []relayIntakeTicket{{ID: id, Message: m, State: "offered"}}}); err != nil {
		t.Fatal(err)
	}
	if err := relayIntakeCommand([]string{"pass", id}, io.Discard); err != nil {
		t.Fatal(err)
	}
	scope := relayAssignment{Project: filepath.Join(state, "work"), Brief: "local project brief"}
	s := harnessSession{Role: "epm", Cwd: state, JobID: "legacy-commission", Write: true, RelayAssignment: &scope, SpoolDir: filepath.Join(state, "spool")}
	c := harnessCall{}
	c.Function.Name = "spawn_agent"
	c.Function.Arguments, _ = json.Marshal(map[string]string{"repo": scope.Project})
	if got := s.executeTool(context.Background(), c); !strings.Contains(got, "cannot delegate") {
		t.Fatal(got)
	}
	if _, err := os.Stat(s.SpoolDir); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestPipePhoneLaunchReceipt(t *testing.T) {
	root := pipeTestState(t)
	req, _ := json.Marshal(pipeRequest{V: 1, Op: "send", ID: pipeTestID, Body: `{"kind":"phone-launch-v1","payload":"readiness"}`})
	for i := 0; i < 2; i++ {
		got, err := pipeTestServe(t, "phone", string(req))
		if err != nil {
			t.Fatal(err)
		}
		receipt, ok := got["receipt"].(map[string]any)
		if !ok || receipt["source_id"] != pipeTestID || receipt["reason"] != "unsigned" || got["duplicate"] != (i == 1) {
			t.Fatal(got)
		}
	}
	recv, err := pipeTestServe(t, "phone", `{"v":1,"op":"recv","max":50}`)
	if err != nil || len(recv["messages"].([]any)) != 1 {
		t.Fatal(recv, err)
	}
	id := recv["messages"].([]any)[0].(map[string]any)["id"].(string)
	if _, err = pipeTestServe(t, "phone", `{"v":1,"op":"ack","ids":["`+id+`"]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := pipeTestServe(t, "phone", string(req)); err != nil {
		t.Fatal(err)
	}
	recv, err = pipeTestServe(t, "phone", `{"v":1,"op":"recv","max":50}`)
	if err != nil || len(recv["messages"].([]any)) != 0 {
		t.Fatal("acknowledged receipt requeued", recv, err)
	}
	req, _ = json.Marshal(pipeRequest{V: 1, Op: "send", ID: pipeTestID, Body: "different"})
	if got, err := pipeTestServe(t, "phone", string(req)); err == nil || got["error"] != "id_conflict" {
		t.Fatal(got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "jobs")); !os.IsNotExist(err) {
		t.Fatal("unsigned receipt created jobs", err)
	}
}

func TestPhoneSignatureAcrossPipeAndRelay(t *testing.T) {
	state := relayTestDirectory(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := authDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authTrust(&key.PublicKey, dir); err != nil {
		t.Fatal(err)
	}
	prior := phoneLaunchStart
	launches := 0
	phoneLaunchStart = func(cwd, id string, commission bool) error {
		launches++
		return phoneTestRegistryStart(cwd, id, commission)
	}
	t.Cleanup(func() { phoneLaunchStart = prior })
	payload := "Report local readiness."
	env, err := authSign(softwareAuthSigner{key}, "pc", pipeTestID, []byte(payload), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{"kind": "phone-launch-v1", "payload": payload, "envelope": env})
	if err != nil {
		t.Fatal(err)
	}
	tampered, _ := json.Marshal(map[string]any{"kind": "phone-launch-v1", "payload": payload + " Changed.", "envelope": env})
	badSend, _ := json.Marshal(pipeRequest{V: 1, Op: "send", ID: "12222222-2222-4222-8222-222222222222", Body: string(tampered)})
	rejected, err := pipeTestServe(t, "phone", string(badSend))
	if err != nil || rejected["receipt"].(map[string]any)["reason"] != "payload_mismatch" || launches != 0 {
		t.Fatal(rejected, err)
	}
	send, _ := json.Marshal(pipeRequest{V: 1, Op: "send", ID: pipeTestID, Body: string(body)})
	reply, err := pipeTestServe(t, "phone", string(send))
	if err != nil {
		t.Fatal(err)
	}
	receipt := reply["receipt"].(map[string]any)
	if receipt["reason"] != "launched" || receipt["job_id"] == "" || receipt["op_id"] != env.OpID || receipt["request_id"] != env.RequestID {
		t.Fatal(reply)
	}
	m := relayTestBlob(t, string(body))
	now := time.Now()
	if err := relayIntakeTick(relayState{Messages: []relayMessage{m}}, &relayState{LastSuccess: &now}, io.Discard); err != nil {
		t.Fatal(err)
	}
	path, _ := relayIntakePath()
	inbox, err := relayIntakeRead(path)
	if err != nil {
		t.Fatal(err)
	}
	ticket := inbox.Tickets[0]
	if ticket.Receipt == nil || ticket.Receipt.Reason != "replayed" || ticket.Receipt.JobID != receipt["job_id"] || ticket.Receipt.OpID != env.OpID || ticket.Receipt.RequestID != env.RequestID || launches != 1 {
		t.Fatal(ticket, launches)
	}
	jobs, err := os.ReadDir(filepath.Join(state, "jobs"))
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
}
