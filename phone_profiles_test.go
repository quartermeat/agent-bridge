package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSignedPhoneCoderFixtureThroughCarlAndObserver(t *testing.T) {
	signer := phoneTestSigner(t)
	if err := os.Chmod(os.Getenv("AGENT_BRIDGE_STATE_DIR"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_BRIDGE_LAUNCH_MODE", "direct")
	req, _ := authUUID()
	const payload = `{"kind":"carl-epm-coder-v1","task":"fizzbuzz-cli-v1"}`
	now := time.Now().UTC()
	env, err := authSign(signer, "pc", req, []byte(payload), now)
	if err != nil {
		t.Fatal(err)
	}
	receipt, handled, err := admitPhoneLaunch(phoneTestWire(t, env, payload), func() time.Time { return now }, func(cwd, id string, commission bool) error {
		if err := phoneTestRegistryStart(cwd, id, commission); err != nil {
			return err
		}
		j, err := readJob(id)
		if err != nil {
			return err
		}
		j.PhoneProfile, j.Model, j.TimeLimit = phoneCoderProfile, "mock-carl", "5s"
		return writeJob(j)
	})
	if err != nil || !handled || receipt.Reason != "launched" {
		t.Fatalf("admission %+v %v", receipt, err)
	}
	parent, err := readJob(receipt.JobID)
	if err != nil {
		t.Fatal(err)
	}
	oldDispatch, oldVerify := phoneCoderDispatch, phoneCoderVerify
	t.Cleanup(func() { phoneCoderDispatch, phoneCoderVerify = oldDispatch, oldVerify })
	phoneCoderDispatch = func(child Job) error {
		for name, data := range map[string]string{"go.mod": "module fizzbuzz\n\ngo 1.24\n", "main.go": phoneVerifyFixture, "main_test.go": "package main\n"} {
			if err := os.WriteFile(filepath.Join(child.Cwd, name), []byte(data), 0600); err != nil {
				return err
			}
		}
		child.WorkerPID, child.CodexPID = os.Getpid(), os.Getpid()
		child.WorkerStart, child.CodexStart = processStart(os.Getpid()), processStart(os.Getpid())
		child.Status = "running"
		if err := writeJob(child); err != nil {
			return err
		}
		go func() { time.Sleep(600 * time.Millisecond); child.Status = "completed"; _ = writeJob(child) }()
		return nil
	}
	phoneCoderVerify = func(string) (map[string]string, error) {
		return map[string]string{"go test ./...": "pass", "go vet ./...": "pass", "go build and fizzbuzz 15": "pass"}, nil
	}
	turns := 0
	phoneCarlMock(t, func(*http.Request) string {
		turns++
		if turns == 1 {
			return `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"start_one_coder","arguments":{}}}]}}`
		}
		return `{"message":{"role":"assistant","content":"FizzBuzz verified: tests, vet and build passed."}}`
	})
	var events bytes.Buffer
	if err := runConfinedPhoneJob(&parent, phoneCoderProfile, &events); err != nil {
		t.Fatal(err)
	}
	var final phoneProgress
	b, err := os.ReadFile(parent.ResultPath)
	if err != nil || json.Unmarshal(b, &final) != nil {
		t.Fatalf("result %q: %v", b, err)
	}
	if final.RequestID != phoneCommissionRequest || final.SignedRequest != req || final.ChildJob != phoneCoderChildPrefix+req || !final.Verified || final.Stage != "final" || final.Status != "completed" || turns != 2 {
		t.Fatalf("final %+v turns=%d", final, turns)
	}
	if !strings.Contains(events.String(), `"stage":"running"`) || !strings.Contains(events.String(), `"stage":"verified"`) {
		t.Fatalf("observer events: %s", events.String())
	}
}

func TestPhoneReaderFixtureUsesOnlySafeViews(t *testing.T) {
	state := pipeTestState(t)
	j := Job{ID: phoneJobPrefix + "11111111-1111-4111-8111-111111111111", Agent: "carl", Role: "epm", Sandbox: "read-only", PhoneProfile: phoneRelayReaderProfile, Model: "mock-carl", TimeLimit: "5s", ResultPath: filepath.Join(state, "result.json")}
	dir, err := jobDir(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(state, "pipe"), 0700); err != nil {
		t.Fatal(err)
	}
	s := pipeState{Peers: map[string]*pipeQueues{"phone": {Inbound: []pipeMessage{{ID: "22222222-2222-4222-8222-222222222222", From: "phone", At: "2026-12-09T00:00:00Z", Body: "signed-secret-body"}}}}, Dedupe: map[string]pipeDedupe{}, Rates: map[string][]int64{}, RemoteRates: map[string]pipeRemoteRate{}}
	if err := pipeSave(filepath.Join(state, "pipe"), s); err != nil {
		t.Fatal(err)
	}
	turns := 0
	phoneCarlMock(t, func(*http.Request) string {
		turns++
		if turns == 1 {
			return `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"read_relay","arguments":{}}},{"function":{"name":"read_pipe","arguments":{}}}]}}`
		}
		return `{"message":{"role":"assistant","content":"One pending phone pipe message."}}`
	})
	var events bytes.Buffer
	if err := runConfinedPhoneJob(&j, phoneRelayReaderProfile, &events); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(j.ResultPath)
	if err != nil {
		t.Fatal(err)
	}
	if turns != 2 || strings.Contains(string(b), "signed-secret-body") || !strings.Contains(string(b), "22222222-2222-4222-8222-222222222222") {
		t.Fatalf("unsafe reader result: %s", b)
	}
}

func TestPhoneProfileTypesRejectAuthoritySmuggling(t *testing.T) {
	for _, tc := range []struct {
		payload string
		want    phoneProfile
	}{
		{`{"kind":"relay-reader-v1"}`, phoneRelayReaderProfile},
		{`{"kind":"carl-epm-coder-v1","task":"fizzbuzz-cli-v1"}`, phoneCoderProfile},
		{`{"kind":"phone-commission-v1","brief":"hello"}`, phoneCommissionProfile},
	} {
		got, err := parsePhoneProfile([]byte(tc.payload))
		if err != nil || got != tc.want {
			t.Fatalf("profile %s = %q, %v", tc.payload, got, err)
		}
	}
	for _, payload := range []string{
		`{"kind":"relay-reader-v1","shell":"id"}`,
		`{"kind":"relay-reader-v1","kind":"carl-epm-coder-v1"}`,
		`{"kind":"carl-epm-coder-v1","task":"arbitrary"}`,
		`{"kind":"carl-epm-coder-v1","task":"fizzbuzz-cli-v1","repo":"/home"}`,
		`{"kind":"carl-epm-coder-v1","task":"fizzbuzz-cli-v1"}{}`,
		`{"kind":"phone-commission-v1","brief":"x","task":"fizzbuzz-cli-v1"}`,
	} {
		if _, err := parsePhoneProfile([]byte(payload)); err == nil {
			t.Fatalf("accepted %s", payload)
		}
	}
}

func TestSignedPhoneProfilesKeepAdmissionAndReplay(t *testing.T) {
	signer := phoneTestSigner(t)
	now := time.Now().UTC()
	for _, payload := range []string{`{"kind":"relay-reader-v1"}`, `{"kind":"carl-epm-coder-v1","task":"fizzbuzz-cli-v1"}`} {
		req, _ := authUUID()
		env, err := authSign(signer, "pc", req, []byte(payload), now)
		if err != nil {
			t.Fatal(err)
		}
		starts := 0
		start := func(cwd, id string, commission bool) error {
			starts++
			if commission {
				t.Fatal("new profile became commission")
			}
			return phoneTestRegistryStart(cwd, id, commission)
		}
		for i := 0; i < 2; i++ {
			r, handled, err := admitPhoneLaunch(phoneTestWire(t, env, payload), func() time.Time { return now }, start)
			want := "launched"
			if i == 1 {
				want = "replayed"
			}
			if err != nil || !handled || r.Reason != want || r.JobID != phoneJobPrefix+req {
				t.Fatalf("profile %s receipt %+v handled=%v err=%v", payload, r, handled, err)
			}
		}
		if starts != 1 {
			t.Fatalf("started %d times", starts)
		}
		r, _, err := admitPhoneLaunch(phoneTestWire(t, env, payload+" "), func() time.Time { return now }, start)
		if err != nil || r.Reason != "payload_mismatch" || starts != 1 {
			t.Fatalf("tamper receipt %+v starts=%d err=%v", r, starts, err)
		}
	}
}

func TestPhoneReaderRedactsBodies(t *testing.T) {
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	if err := os.Mkdir(filepath.Join(state, "pipe"), 0700); err != nil {
		t.Fatal(err)
	}
	s := pipeState{Peers: map[string]*pipeQueues{"phone": {Inbound: []pipeMessage{{ID: "11111111-1111-4111-8111-111111111111", From: "phone", At: "now", Body: "secret-body"}}}}, Dedupe: map[string]pipeDedupe{}, Rates: map[string][]int64{}, RemoteRates: map[string]pipeRemoteRate{}}
	if err := pipeSave(filepath.Join(state, "pipe"), s); err != nil {
		t.Fatal(err)
	}
	v, err := readPhoneViews()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(v)
	if strings.Contains(string(b), "secret-body") || !strings.Contains(string(b), "11111111-1111-4111-8111-111111111111") {
		t.Fatalf("unsafe view: %s", b)
	}
}

func TestPhoneCoderIdempotentAndConfined(t *testing.T) {
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	t.Setenv("AGENT_BRIDGE_LAUNCH_MODE", "direct")
	parentDir := filepath.Join(state, "requests", "11111111-1111-4111-8111-111111111111")
	if err := os.MkdirAll(parentDir, 0700); err != nil {
		t.Fatal(err)
	}
	parent := Job{ID: phoneJobPrefix + "11111111-1111-4111-8111-111111111111", Cwd: parentDir, Agent: "carl", Role: "epm", Status: "running", TimeLimit: "1m"}
	id := phoneCoderChildPrefix + "11111111-1111-4111-8111-111111111111"
	a, err := ensurePhoneCoder(&parent, id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ensurePhoneCoder(&parent, id)
	if err != nil || a.ID != b.ID || a.Cwd != b.Cwd || !a.NetworkDisabled || a.SpawnedBy.AgentID != parent.ID {
		t.Fatalf("child mismatch: %+v %+v %v", a, b, err)
	}
	if files, err := inspectPhoneCoderFiles(a.Cwd); err == nil || files != nil {
		t.Fatalf("accepted empty repo: %v %v", files, err)
	}
	for _, name := range []string{"go.mod", "main.go", "main_test.go"} {
		if err := os.WriteFile(filepath.Join(a.Cwd, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if files, err := inspectPhoneCoderFiles(a.Cwd); err != nil || len(files) != 3 {
		t.Fatalf("files %v %v", files, err)
	}
	if err := os.WriteFile(filepath.Join(a.Cwd, "host.sh"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectPhoneCoderFiles(a.Cwd); err == nil {
		t.Fatal("accepted extra file")
	}
	if err := os.Remove(filepath.Join(a.Cwd, "host.sh")); err != nil {
		t.Fatal(err)
	}
	if filepath.Base(a.Cwd) != id || !phoneDigest.MatchString(a.PhoneLaunchSHA256) {
		t.Fatal("child repository or digest mismatch")
	}
	changed := parent
	changed.ID = phoneJobPrefix + "22222222-2222-4222-8222-222222222222"
	if _, err := ensurePhoneCoder(&changed, id); err == nil {
		t.Fatal("accepted unrelated parent")
	}
}

func TestPhoneProgressCorrelation(t *testing.T) {
	state := pipeTestState(t)
	p := phoneProgress{Kind: "phone-profile-status-v1", RequestID: phoneCommissionRequest, CommissionRequest: phoneCommissionRequest, SignedRequest: "11111111-1111-4111-8111-111111111111", ParentJob: phoneJobPrefix + "11111111-1111-4111-8111-111111111111", Profile: phoneRelayReaderProfile, Stage: "accepted"}
	if code := sendPhoneProgress(p); code != "" {
		t.Fatal(code)
	}
	if code := sendPhoneProgress(p); code != "" {
		t.Fatal(code)
	}
	s, err := pipeLoad(filepath.Join(state, "pipe"))
	if err != nil {
		t.Fatal(err)
	}
	q := s.Peers["phone"]
	if q == nil || len(q.Outbound) != 1 || !strings.Contains(q.Outbound[0].Body, phoneCommissionRequest) {
		t.Fatalf("progress %+v", q)
	}
}
