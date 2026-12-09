package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func phoneTestRegistryStart(cwd, id string, commission bool) error {
	payload, err := os.ReadFile(filepath.Join(cwd, "prompt.txt"))
	if err != nil {
		return err
	}
	dir, err := jobDir(id)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "prompt.txt"), payload, 0600); err != nil {
		return err
	}
	return writeJob(Job{ID: id, Name: id, PhoneLaunchSHA256: fmt.Sprintf("%x", sha256.Sum256(payload)), Cwd: cwd, Role: "epm", Agent: "carl", Model: "m", Sandbox: "read-only", Status: "running", ResultPath: filepath.Join(dir, "result.txt")})
}

func phoneTestSigner(t *testing.T) softwareAuthSigner {
	t.Helper()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := authDir()
	if _, err = authTrust(&key.PublicKey, dir); err != nil {
		t.Fatal(err)
	}
	return softwareAuthSigner{key}
}

func phoneTestWire(t *testing.T, e launchEnvelope, payload string) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"kind": phoneKind, "envelope": e, "payload": payload})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPhoneConcurrentAdmission(t *testing.T) {
	s := phoneTestSigner(t)
	now := time.Now().UTC()
	const payload = "signed bytes\n"
	req, _ := authUUID()
	e, err := authSign(s, "pc", req, []byte(payload), now)
	if err != nil {
		t.Fatal(err)
	}
	body := phoneTestWire(t, e, payload)
	var created, launched atomic.Int32
	start := func(cwd, id string, commission bool) error {
		created.Add(1)
		return phoneTestRegistryStart(cwd, id, commission)
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, ok, err := admitPhoneLaunch(body, func() time.Time { return now }, start)
			if err != nil || !ok || r.RequestID != req || r.JobID != phoneJobPrefix+req || (r.Reason != "launched" && r.Reason != "replayed") {
				t.Errorf("receipt %+v err=%v", r, err)
			}
			if r.Reason == "launched" {
				launched.Add(1)
			}
		}()
	}
	wg.Wait()
	if created.Load() != 1 || launched.Load() != 1 {
		t.Fatalf("creates=%d launch receipts=%d", created.Load(), launched.Load())
	}
	dir, _ := authDir()
	if got := authVerify(e, []byte(payload), "pc", dir, now); got != "replayed" {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		data  string
		clock time.Time
		want  string
	}{
		{payload, now.Add(time.Hour), "replayed"}, {payload + " ", now.Add(time.Hour), "payload_mismatch"},
	} {
		r, _, err := admitPhoneLaunch(phoneTestWire(t, e, tc.data), func() time.Time { return tc.clock }, start)
		if err != nil || r.Reason != tc.want {
			t.Fatal(r, err)
		}
	}
	newOp, _ := authSign(s, "pc", req, []byte(payload), now)
	r, _, err := admitPhoneLaunch(phoneTestWire(t, newOp, payload), time.Now, start)
	if err != nil || r.Reason != "replayed" || r.JobID != phoneJobPrefix+req {
		t.Fatal(r, err)
	}
	newOp, _ = authSign(s, "pc", req, []byte("different"), now)
	r, _, err = admitPhoneLaunch(phoneTestWire(t, newOp, "different"), time.Now, start)
	if err != nil || r.Reason != "request_conflict" || r.JobID != "" {
		t.Fatal(r, err)
	}
}

func TestPhoneRejectBeforeClaims(t *testing.T) {
	s := phoneTestSigner(t)
	now := time.Now().UTC()
	req, _ := authUUID()
	for _, tc := range []struct {
		target, prompt, body string
		when                 time.Time
		want                 string
	}{
		{"pc", "ok", "changed", now, "payload_mismatch"}, {"other", "ok", "ok", now, "wrong_target"}, {"pc", "ok", "ok", now.Add(time.Hour), "expired"}, {"pc", `{"kind":"unknown"}`, `{"kind":"unknown"}`, now, "invalid_payload"},
	} {
		e, _ := authSign(s, tc.target, req, []byte(tc.prompt), now)
		r, _, err := admitPhoneLaunch(phoneTestWire(t, e, tc.body), func() time.Time { return tc.when }, nil)
		if err != nil || r.Reason != tc.want || r.JobID != "" {
			t.Fatal(r, err)
		}
		dir, _ := authDir()
		if _, err := os.Stat(phoneOpPath(dir, e.OpID)); !os.IsNotExist(err) {
			t.Fatal("rejected claim persisted")
		}
	}
	for _, tc := range []struct{ in, want string }{
		{`{"kind":"phone-launch-v1","payload":"x"}`, "unsigned"},
		{`{"kind":"phone-launch-v1","kind":"phone-launch-v1","payload":"x"}`, "invalid_envelope"},
		{`{"kind":"phone-launch-v1","payload":"x","write":true}`, "invalid_envelope"},
		{`{"kind":"phone-launch-v1","payload":"x","envelope":{"sig":"a","SIG":"b"}}`, "invalid_envelope"},
		{`{"kind":"phone-launch-v1","payload":"x"}{}`, "invalid_envelope"},
	} {
		r, ok, err := phoneLaunch([]byte(tc.in))
		if err != nil || !ok || r.Reason != tc.want {
			t.Fatal(r, ok, err)
		}
	}
	dir, _ := authDir()
	e, _ := authSign(s, "pc", req, []byte("ok"), now)
	if r := authVerify(e, []byte("ok"), "pc", dir, now); r != "valid" {
		t.Fatal(r)
	}
	r, _, err := admitPhoneLaunch(phoneTestWire(t, e, "ok"), time.Now, nil)
	if err != nil || r.Reason != "replayed" || r.JobID != "" {
		t.Fatal(r, err)
	}
}

func TestPhoneInterruptedBeforeDispatch(t *testing.T) {
	s := phoneTestSigner(t)
	req, _ := authUUID()
	e, _ := authSign(s, "pc", req, []byte("go"), time.Now())
	body := phoneTestWire(t, e, "go")
	interrupted := func(cwd, id string, commission bool) error {
		if err := phoneTestRegistryStart(cwd, id, commission); err != nil {
			return err
		}
		j, err := readJob(id)
		if err != nil {
			return err
		}
		j.Status = "queued"
		if err = writeJob(j); err != nil {
			return err
		}
		return errors.New("simulated interruption")
	}
	r, _, err := admitPhoneLaunch(body, time.Now, interrupted)
	if err == nil || r.JobID != "" || r.Reason != "launch_failed" {
		t.Fatal(r, err)
	}
	var resumes int
	orig := phoneResume
	t.Cleanup(func() { phoneResume = orig })
	phoneResume = func(j Job) error { resumes++; j.Status = "running"; return writeJob(j) }
	r, _, err = admitPhoneLaunch(body, func() time.Time { return time.Now().Add(time.Hour) }, nil)
	if err != nil || r.Reason != "expired" || resumes != 0 {
		t.Fatal(r, err)
	}
	for i := 0; i < 2; i++ {
		r, _, err = admitPhoneLaunch(body, time.Now, nil)
		if err != nil || r.JobID != phoneJobPrefix+req || r.Reason != "replayed" {
			t.Fatal(r, err)
		}
	}
	if resumes != 1 {
		t.Fatal(resumes)
	}
}

func TestPhoneSignedCommission(t *testing.T) {
	s := phoneTestSigner(t)
	req, _ := authUUID()
	payload := `{"kind":"phone-commission-v1","brief":"Prepare a test estimate."}`
	e, _ := authSign(s, "pc", req, []byte(payload), time.Now())
	r, _, err := admitPhoneLaunch(phoneTestWire(t, e, payload), time.Now, phoneTestRegistryStart)
	if err != nil || r.Reason != "launched" {
		t.Fatal(r, err)
	}
	j, err := readJob(r.JobID)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			fmt.Fprint(w, "{}")
			return
		}
		var body struct {
			Tools    []any
			Messages []harnessMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Tools) > 0 || len(body.Messages) < 2 || !strings.Contains(body.Messages[0].Content, "commissioned Markdown") {
			t.Error("unexpected model request", err)
		}
		fmt.Fprintln(w, `{"message":{"role":"assistant","content":"# Estimate"},"done":true}`)
	}))
	defer server.Close()
	fakeOllama(t, server.Client().Transport.RoundTrip)
	t.Setenv("OLLAMA_HOST", server.URL)
	var events, stderr bytes.Buffer
	if err := runOllamaJob(&j, []byte(payload), &events, &stderr); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(j.Cwd, "docs", "commission.md"))
	if err != nil || string(b) != "# Estimate" || j.Status != "completed" {
		t.Fatal(string(b), j.Status, err)
	}
	h := harnessSession{PhonePrompt: true, PhoneCommission: true}
	for _, name := range []string{"spawn_agent", "run_command", "write_file", "read_file"} {
		var c harnessCall
		c.Function.Name = name
		if !strings.HasPrefix(h.executeTool(context.Background(), c), "error:") {
			t.Fatal(name)
		}
	}
}

func TestPhonePreviouslyDispatchedRecoveryAndRetirement(t *testing.T) {
	s := phoneTestSigner(t)
	req, _ := authUUID()
	payload := "sample"
	e, _ := authSign(s, "pc", req, []byte(payload), time.Now())
	body := phoneTestWire(t, e, payload)
	r, _, err := admitPhoneLaunch(body, time.Now, phoneTestRegistryStart)
	if err != nil || r.Reason != "launched" {
		t.Fatal(r, err)
	}
	j, err := readJob(r.JobID)
	if err != nil {
		t.Fatal(err)
	}
	j.Status = "queued"
	if err := writeJob(j); err != nil {
		t.Fatal(err)
	}
	orig := phoneResume
	t.Cleanup(func() { phoneResume = orig })
	resumes := 0
	phoneResume = func(j Job) error { resumes++; j.Status = "running"; return writeJob(j) }
	r, _, err = admitPhoneLaunch(body, time.Now, nil)
	if err != nil || resumes != 1 || r.Reason != "replayed" {
		t.Fatal(r, err, resumes)
	}
	dir, _ := jobDir(j.ID)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	for _, now := range []func() time.Time{time.Now, func() time.Time { return time.Now().Add(time.Hour) }} {
		r, _, err = admitPhoneLaunch(body, now, nil)
		if err != nil || r.JobID != j.ID || r.Reason != "replayed" {
			t.Fatal(r, err)
		}
	}
	e.Sig = "invalid"
	r, _, err = admitPhoneLaunch(phoneTestWire(t, e, payload), time.Now, nil)
	if err != nil || r.JobID != "" || r.Reason != "invalid_signature" {
		t.Fatal(r, err)
	}
}

func TestPhoneWorkerGate(t *testing.T) {
	phoneTestSigner(t)
	req, _ := authUUID()
	id := phoneJobPrefix + req
	dir, _ := jobDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	j := Job{ID: id, Status: "queued"}
	if err := writeJob(j); err != nil {
		t.Fatal(err)
	}
	var workers atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := withPhoneWorker(id, func(string) error { workers.Add(1); j.Status = "starting"; return writeJob(j) })
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if workers.Load() != 1 {
		t.Fatal(workers.Load())
	}
}
