package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const pipeTestID = "123e4567-e89b-42d3-a456-426614174000"

func pipeTestState(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.Chmod(d, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_BRIDGE_STATE_DIR", d)
	return d
}

func pipeTestServe(t *testing.T, peer, request string) (map[string]any, error) {
	t.Helper()
	var out bytes.Buffer
	err := pipeServe([]string{"--peer", peer}, strings.NewReader(request), &out)
	var response map[string]any
	if json.Unmarshal(out.Bytes(), &response) != nil {
		t.Fatalf("invalid response: %q", out.String())
	}
	return response, err
}

func TestPipeRoundTripAndAck(t *testing.T) {
	d := pipeTestState(t)
	r, err := pipeExecuteLocal("phone", "desktop", pipeRequest{V: 1, Op: "send", ID: pipeTestID, Body: "hello"})
	if err != "" || r.(map[string]any)["duplicate"] != false {
		t.Fatalf("send: %v %s", r, err)
	}
	for i := 0; i < 2; i++ {
		got, e := pipeTestServe(t, "phone", `{"v":1,"op":"recv","max":50}`)
		if e != nil {
			t.Fatal(e)
		}
		messages := got["messages"].([]any)
		if len(messages) != 1 || messages[0].(map[string]any)["body"] != "hello" || messages[0].(map[string]any)["from"] != "desktop" {
			t.Fatalf("recv: %v", got)
		}
	}
	got, e := pipeTestServe(t, "phone", `{"v":1,"op":"ack","ids":["`+pipeTestID+`"]}`)
	if e != nil || got["acked"] != float64(1) {
		t.Fatalf("ack: %v %v", got, e)
	}
	got, e = pipeTestServe(t, "phone", `{"v":1,"op":"recv","max":50}`)
	if e != nil || len(got["messages"].([]any)) != 0 {
		t.Fatalf("after ack: %v %v", got, e)
	}
	got, e = pipeTestServe(t, "phone", `{"v":1,"op":"send","id":"`+pipeTestID+`","body":"from phone"}`)
	if e != nil || got["duplicate"] != false {
		t.Fatalf("inbound send: %v %v", got, e)
	}
	inbox, code := pipeExecuteLocal("phone", "local", pipeRequest{V: 1, Op: "recv", Max: 50})
	if code != "" {
		t.Fatal(code)
	}
	msg := inbox.(map[string]any)["messages"].([]map[string]any)
	if len(msg) != 1 || msg[0]["untrusted"] != true || msg[0]["from"] != "phone" {
		t.Fatalf("inbox: %v", msg)
	}
	ack, code := pipeExecuteLocal("phone", "local", pipeRequest{V: 1, Op: "ack", IDs: []string{pipeTestID}})
	if code != "" || ack.(map[string]any)["acked"] != 1 {
		t.Fatalf("local ack: %v %s", ack, code)
	}
	duplicate, serveErr := pipeTestServe(t, "phone", `{"v":1,"op":"send","id":"`+pipeTestID+`","body":"from phone"}`)
	if serveErr != nil || duplicate["duplicate"] != true {
		t.Fatalf("after ack dedupe: %v %v", duplicate, serveErr)
	}
	audit, readErr := os.ReadFile(filepath.Join(d, "pipe", "audit.jsonl"))
	if readErr != nil || bytes.Contains(audit, []byte("from phone")) || bytes.Contains(audit, []byte("hello")) {
		t.Fatalf("audit leaked body or read failed: %v", readErr)
	}
}

func TestPipeDedupeConflictAndIsolation(t *testing.T) {
	pipeTestState(t)
	req := `{"v":1,"op":"send","id":"` + pipeTestID + `","body":"hello"}`
	first, e := pipeTestServe(t, "phone", req)
	if e != nil || first["duplicate"] != false {
		t.Fatalf("first: %v %v", first, e)
	}
	second, e := pipeTestServe(t, "phone", req)
	if e != nil || second["duplicate"] != true {
		t.Fatalf("duplicate: %v %v", second, e)
	}
	conflict, e := pipeTestServe(t, "phone", strings.Replace(req, "hello", "other", 1))
	if e == nil || conflict["error"] != "id_conflict" {
		t.Fatalf("conflict: %v %v", conflict, e)
	}
	cross, e := pipeTestServe(t, "tablet", `{"v":1,"op":"ack","ids":["`+pipeTestID+`"]}`)
	if e != nil || cross["acked"] != float64(0) {
		t.Fatalf("cross ack: %v %v", cross, e)
	}
	got, code := pipeExecuteLocal("phone", "local", pipeRequest{V: 1, Op: "recv", Max: 50})
	if code != "" || len(got.(map[string]any)["messages"].([]map[string]any)) != 1 {
		t.Fatalf("message lost: %v %s", got, code)
	}
}

func TestPipeQueuedDedupeOutlivesSevenDays(t *testing.T) {
	pipeTestState(t)
	old := pipeNow
	base := time.Now()
	pipeNow = func() time.Time { return base }
	defer func() { pipeNow = old }()
	req := pipeRequest{V: 1, Op: "send", ID: pipeTestID, Body: "held"}
	if _, code := pipeExecute("phone", req, true); code != "" {
		t.Fatal(code)
	}
	pipeNow = func() time.Time { return base.Add(8 * 24 * time.Hour) }
	got, code := pipeExecute("phone", req, true)
	if code != "" || got.(map[string]any)["duplicate"] != true {
		t.Fatalf("queued dedupe: %v %s", got, code)
	}
	conflict := req
	conflict.Body = "changed"
	if _, code := pipeExecute("phone", conflict, true); code != "id_conflict" {
		t.Fatalf("queued conflict: %s", code)
	}
}

func TestPipeHostileRequests(t *testing.T) {
	d := pipeTestState(t)
	t.Setenv("SSH_ORIGINAL_COMMAND", "rm -rf /; pipe send --peer other")
	cases := []string{
		`{"v":1,"op":"send","id":"` + pipeTestID + `","body":"x","from":"admin"}`,
		`{"v":1,"op":"ping","extra":1}`,
		`{"v":2,"op":"ping"}`,
		`{"v":1,"op":"ping"} {"v":1,"op":"ping"}`,
		`{"v":1,"op":"ping","op":"send"}`,
		`{"v":1,"op":"send","id":"bad","body":"x"}`,
		`{"v":1,"op":"send","id":"` + pipeTestID + `","body":""}`,
		`{"v":1,"op":"send","id":"` + pipeTestID + `","body":"\u0000"}`,
		`{"v":1,"op":"recv","max":51}`,
		`{"v":1,"op":"ack","ids":["bad"]}`,
		`{"v":1,"op":"ping"`,
		`{"v":1,"op":"send","id":"` + pipeTestID + `","body":"` + strings.Repeat("x", pipeBodyLimit+1) + `"}`,
		strings.Repeat(" ", pipeRequestLimit+1),
		string([]byte{'{', '"', 'v', '"', ':', '1', ',', '"', 'o', 'p', '"', ':', '"', 'p', 'i', 'n', 'g', '"', ',', '"', 'x', '"', ':', '"', 0xff, '"', '}'}),
	}
	for i, input := range cases {
		got, err := pipeTestServe(t, "phone", input)
		if err == nil || got["ok"] != false {
			t.Fatalf("case %d: %v %v", i, got, err)
		}
	}
	for _, peer := range []string{"../x", "Phone", "a/b", "", strings.Repeat("a", 33)} {
		var out bytes.Buffer
		if err := pipeServe([]string{"--peer", peer}, strings.NewReader(`{"v":1,"op":"ping"}`), &out); err == nil {
			t.Fatalf("accepted peer %q", peer)
		}
	}
	got, err := pipeTestServe(t, "phone", `{"v":1,"op":"ping"}`)
	if err != nil || got["peer"] != "phone" {
		t.Fatalf("ping: %v %v", got, err)
	}
	pipeTestServe(t, "phone", `{"v":1,"op":"send","id":"`+pipeTestID+`","body":"audit-secret","from":"admin"}`)
	audit, readErr := os.ReadFile(filepath.Join(d, "pipe", "audit.jsonl"))
	if readErr != nil || bytes.Contains(audit, []byte("audit-secret")) {
		t.Fatalf("invalid audit leak: %v", readErr)
	}
}

func TestPipeDeadlineAndLimits(t *testing.T) {
	pipeTestState(t)
	old := pipeReadTimeout
	pipeReadTimeout = 20 * time.Millisecond
	defer func() { pipeReadTimeout = old }()
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	var out bytes.Buffer
	start := time.Now()
	err := pipeServe([]string{"--peer", "phone"}, r, &out)
	if err == nil || time.Since(start) > time.Second || !strings.Contains(out.String(), `"timeout"`) {
		t.Fatalf("deadline: %v %s", err, out.String())
	}
	now := pipeNow
	base := time.Now()
	pipeNow = func() time.Time { return base }
	defer func() { pipeNow = now }()
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("123e4567-e89b-42d3-a456-%012x", i)
		_, code := pipeExecuteLocal("phone", "local", pipeRequest{V: 1, Op: "send", ID: id, Body: "x"})
		if code != "" {
			t.Fatalf("send %d: %s", i, code)
		}
	}
	_, code := pipeExecuteLocal("phone", "local", pipeRequest{V: 1, Op: "send", ID: "123e4567-e89b-42d3-a456-999999999999", Body: "x"})
	if code != "rate_limited" {
		t.Fatalf("limit: %s", code)
	}
	pipeNow = func() time.Time { return base.Add(2 * time.Minute) }
	_, code = pipeExecuteLocal("phone", "local", pipeRequest{V: 1, Op: "send", ID: "123e4567-e89b-42d3-a456-999999999999", Body: "x"})
	if code != "" {
		t.Fatalf("rate recovery: %s", code)
	}
}

func TestPipePermissionsAndSymlinks(t *testing.T) {
	d := pipeTestState(t)
	_, code := pipeExecuteLocal("phone", "local", pipeRequest{V: 1, Op: "send", ID: pipeTestID, Body: "x"})
	if code != "" {
		t.Fatal(code)
	}
	for path, want := range map[string]os.FileMode{filepath.Join(d, "pipe"): 0700, filepath.Join(d, "pipe", "lock"): 0600, filepath.Join(d, "pipe", "state.json"): 0600, filepath.Join(d, "pipe", "audit.jsonl"): 0600} {
		info, err := os.Lstat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("mode %s: %v %v", path, info, err)
		}
	}
	state := filepath.Join(d, "pipe", "state.json")
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(d, "other"), state); err != nil {
		t.Fatal(err)
	}
	_, code = pipeStatus()
	if code != "state_error" {
		t.Fatalf("symlink accepted: %s", code)
	}
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(d, "pipe"), 0755); err != nil {
		t.Fatal(err)
	}
	_, code = pipeStatus()
	if code != "state_error" {
		t.Fatalf("loose mode accepted: %s", code)
	}
}

func TestPipeResponseAndQueueBounds(t *testing.T) {
	pipeTestState(t)
	d, err := pipeStateDir()
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("q", pipeBodyLimit)
	q := &pipeQueues{Inbound: []pipeMessage{}, Outbound: []pipeMessage{}}
	for i := 0; i < 30; i++ {
		m := pipeMessage{ID: fmt.Sprintf("123e4567-e89b-42d3-a456-%012x", i), From: "phone", At: time.Now().UTC().Format(time.RFC3339Nano), Body: body}
		q.Inbound = append(q.Inbound, m)
		q.Outbound = append(q.Outbound, m)
	}
	s := pipeState{Peers: map[string]*pipeQueues{"phone": q}, Dedupe: map[string]pipeDedupe{}, Rates: map[string][]int64{}}
	if err := pipeSave(d, s); err != nil {
		t.Fatal(err)
	}
	for _, remote := range []bool{false, true} {
		got, code := pipeExecute("phone", pipeRequest{V: 1, Op: "recv", Max: 50}, remote)
		if code != "" {
			t.Fatal(code)
		}
		wire, err := json.Marshal(got)
		if err != nil || len(wire)+1 > pipeResponseLimit {
			t.Fatalf("response size %d: %v", len(wire), err)
		}
		messages := got.(map[string]any)["messages"]
		if remote {
			v := messages.([]pipeMessage)
			if len(v) == 0 || len(v) >= 30 || len(v[0].Body) != pipeBodyLimit {
				t.Fatalf("remote count %d", len(v))
			}
		} else {
			v := messages.([]map[string]any)
			if len(v) == 0 || len(v) >= 30 || len(v[0]["body"].(string)) != pipeBodyLimit {
				t.Fatalf("local count %d", len(v))
			}
		}
	}
	q.Outbound = make([]pipeMessage, pipeQueueLimit)
	for i := range q.Outbound {
		q.Outbound[i].Body = "x"
	}
	_, code, _ := pipeSend(&s, q, "phone", "local", pipeRequest{V: 1, Op: "send", ID: pipeTestID, Body: "x"}, false, time.Now())
	if code != "queue_full" {
		t.Fatalf("count cap: %s", code)
	}
	q.Outbound = make([]pipeMessage, pipeByteLimit/pipeBodyLimit)
	for i := range q.Outbound {
		q.Outbound[i].Body = body
	}
	_, code, _ = pipeSend(&s, q, "phone", "local", pipeRequest{V: 1, Op: "send", ID: pipeTestID, Body: "x"}, false, time.Now())
	if code != "queue_full" {
		t.Fatalf("byte cap: %s", code)
	}
}

func TestPipeAuthorizedKey(t *testing.T) {
	_, pub, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	blob := make([]byte, 51)
	binary.BigEndian.PutUint32(blob[:4], 11)
	copy(blob[4:15], "ssh-ed25519")
	binary.BigEndian.PutUint32(blob[15:19], 32)
	copy(blob[19:], pub.Public().(ed25519.PublicKey))
	key := "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob)
	path := filepath.Join(t.TempDir(), "key.pub")
	if err := os.WriteFile(path, []byte(key+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if err := pipeAuthorizedKey([]string{"--peer", "phone", "--pub", path}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), `restrict,command="/`) || !strings.Contains(out.String(), " pipe serve --peer phone\" ssh-ed25519 ") || !strings.HasPrefix(stderr.String(), "SHA256:") {
		t.Fatalf("output: %q %q", out.String(), stderr.String())
	}
	for _, bad := range []string{"command=evil " + key, key + "\n" + key, "-----BEGIN OPENSSH PRIVATE KEY-----", "ssh-rsa " + base64.StdEncoding.EncodeToString(blob)} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if err := pipeAuthorizedKey([]string{"--peer", "phone", "--pub", path}, io.Discard, io.Discard); err == nil {
			t.Fatalf("accepted key: %q", bad)
		}
	}
}

func TestPipeConcurrentProcesses(t *testing.T) {
	d := pipeTestState(t)
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("123e4567-e89b-42d3-a456-%012x", i)
			cmd := exec.Command(os.Args[0], "-test.run=^TestPipeProcessHelper$")
			cmd.Env = append(os.Environ(), "PIPE_TEST_PROCESS=1", "PIPE_TEST_ID="+id, "AGENT_BRIDGE_STATE_DIR="+d)
			if b, err := cmd.CombinedOutput(); err != nil {
				errs <- fmt.Errorf("%v: %s", err, b)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	got, code := pipeExecuteLocal("phone", "local", pipeRequest{V: 1, Op: "recv", Max: 50})
	if code != "" || len(got.(map[string]any)["messages"].([]map[string]any)) != n {
		t.Fatalf("concurrent sends: %v %s", got, code)
	}
}

func TestPipeProcessHelper(t *testing.T) {
	if os.Getenv("PIPE_TEST_PROCESS") != "1" {
		return
	}
	_, code := pipeExecute("phone", pipeRequest{V: 1, Op: "send", ID: os.Getenv("PIPE_TEST_ID"), Body: "hi"}, true)
	if code != "" {
		t.Fatal(code)
	}
}

func TestPipeLocalCLI(t *testing.T) {
	pipeTestState(t)
	var out bytes.Buffer
	if err := pipeLocal("send", []string{"--peer", "phone", "--from", "desktop"}, strings.NewReader("hello"), &out); err != nil {
		t.Fatal(err)
	}
	var sent struct {
		ID string `json:"id"`
		OK bool   `json:"ok"`
	}
	if err := json.Unmarshal(out.Bytes(), &sent); err != nil || !sent.OK || !pipeUUID(sent.ID) {
		t.Fatalf("send output: %s %v", out.String(), err)
	}
	got, e := pipeTestServe(t, "phone", `{"v":1,"op":"recv","max":1}`)
	if e != nil || len(got["messages"].([]any)) != 1 {
		t.Fatalf("remote recv: %v %v", got, e)
	}
	pipeTestServe(t, "phone", `{"v":1,"op":"send","id":"`+pipeTestID+`","body":"reply"}`)
	out.Reset()
	if err := pipeLocal("inbox", []string{"--peer", "phone"}, nil, &out); err != nil || !strings.Contains(out.String(), `"untrusted":true`) {
		t.Fatalf("inbox: %s %v", out.String(), err)
	}
	out.Reset()
	if err := pipeLocal("ack", []string{"--peer", "phone", pipeTestID}, nil, &out); err != nil || !strings.Contains(out.String(), `"acked":1`) {
		t.Fatalf("ack: %s %v", out.String(), err)
	}
	out.Reset()
	if err := pipeLocal("status", nil, nil, &out); err != nil || !strings.Contains(out.String(), `"phone"`) {
		t.Fatalf("status: %s %v", out.String(), err)
	}
}

func TestPipeSenderNamespaceAndUUIDCase(t *testing.T) {
	pipeTestState(t)
	upper := strings.ToUpper(pipeTestID)
	var out bytes.Buffer
	if err := pipeLocal("send", []string{"--peer", "phone", "--from", "phone"}, strings.NewReader("spoof"), &out); err == nil || !strings.Contains(out.String(), `"bad_request"`) {
		t.Fatalf("CLI accepted peer sender: %s %v", out.String(), err)
	}
	if _, code := pipeExecuteLocal("phone", "phone", pipeRequest{Op: "send", ID: pipeTestID, Body: "spoof"}); code != "bad_request" {
		t.Fatalf("accepted remote peer as local sender: %s", code)
	}
	first, err := pipeTestServe(t, "phone", `{"v":1,"op":"send","id":"`+upper+`","body":"remote"}`)
	if err != nil || first["id"] != pipeTestID {
		t.Fatalf("uppercase send: %v %v", first, err)
	}
	duplicate, err := pipeTestServe(t, "phone", `{"v":1,"op":"send","id":"`+pipeTestID+`","body":"remote"}`)
	if err != nil || duplicate["duplicate"] != true {
		t.Fatalf("case dedupe: %v %v", duplicate, err)
	}
	if _, code := pipeExecuteLocal("phone", "desktop", pipeRequest{Op: "send", ID: pipeTestID, Body: "local"}); code != "" {
		t.Fatalf("cross direction ID rejected: %s", code)
	}
	ack, err := pipeTestServe(t, "phone", `{"v":1,"op":"ack","ids":["`+upper+`"]}`)
	if err != nil || ack["acked"] != float64(1) {
		t.Fatalf("uppercase ack: %v %v", ack, err)
	}
	bad, err := pipeTestServe(t, "phone", `{"v":1,"op":"ack","ids":["`+upper+`","`+pipeTestID+`"]}`)
	if err == nil || bad["error"] != "bad_request" {
		t.Fatalf("case duplicate ack IDs: %v %v", bad, err)
	}
}

func TestPipeAckDoesNotRevealOtherQueues(t *testing.T) {
	d := pipeTestState(t)
	if _, code := pipeExecuteLocal("phone", "desktop", pipeRequest{Op: "send", ID: pipeTestID, Body: "private"}); code != "" {
		t.Fatal(code)
	}
	for _, id := range []string{pipeTestID, "123e4567-e89b-42d3-a456-426614174001"} {
		got, err := pipeTestServe(t, "tablet", `{"v":1,"op":"ack","ids":["`+id+`"]}`)
		if err != nil || got["acked"] != float64(0) {
			t.Fatalf("ack leaked queue: %v %v", got, err)
		}
	}
	got, err := pipeTestServe(t, "phone", `{"v":1,"op":"ack","ids":["`+pipeTestID+`"]}`)
	if err != nil || got["acked"] != float64(1) {
		t.Fatalf("own ack: %v %v", got, err)
	}
	b, err := os.ReadFile(filepath.Join(d, "pipe", "audit.jsonl"))
	if err != nil || !bytes.Contains(b, []byte(`"ids":["`+pipeTestID+`"]`)) || bytes.Contains(b, []byte("private")) {
		t.Fatalf("ack audit: %s %v", b, err)
	}
}

func TestPipeAckAuditIDsBounded(t *testing.T) {
	d := pipeTestState(t)
	ids := make([]string, 20)
	for i := range ids {
		ids[i] = fmt.Sprintf("123e4567-e89b-42d3-a456-%012x", i)
		if _, code := pipeExecuteLocal("phone", "desktop", pipeRequest{Op: "send", ID: ids[i], Body: "x"}); code != "" {
			t.Fatal(code)
		}
	}
	got, err := pipeTestServe(t, "phone", `{"v":1,"op":"ack","ids":["`+strings.Join(ids, `","`)+`"]}`)
	if err != nil || got["acked"] != float64(len(ids)) {
		t.Fatalf("ack: %v %v", got, err)
	}
	b, err := os.ReadFile(filepath.Join(d, "pipe", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(b), []byte{'\n'})
	var event pipeAudit
	if err := json.Unmarshal(lines[len(lines)-1], &event); err != nil || len(event.IDs) != pipeAuditIDLimit {
		t.Fatalf("bounded ack audit: %d %v", len(event.IDs), err)
	}
}

func TestPipeDedupeCapByPeerAndDirection(t *testing.T) {
	base := time.Now()
	target := "phone:in"
	s := pipeState{Peers: map[string]*pipeQueues{}, Dedupe: map[string]pipeDedupe{}, Rates: map[string][]int64{}}
	q := &pipeQueues{}
	for i := 0; i < pipeDedupeLimit; i++ {
		id := fmt.Sprintf("123e4567-e89b-42d3-a456-%012x", i)
		s.Dedupe[target+":phone:"+id] = pipeDedupe{Target: target, At: base.UnixNano()}
	}
	req := pipeRequest{Op: "send", ID: "123e4567-e89b-42d3-a456-ffffffffffff", Body: "new"}
	if _, code, _ := pipeSend(&s, q, "phone", "phone", req, true, base); code != "queue_full" {
		t.Fatalf("young cap: %s", code)
	}
	if _, code, _ := pipeSend(&s, q, "tablet", "tablet", req, true, base); code != "" {
		t.Fatalf("other peer cap: %s", code)
	}
	for k, v := range s.Dedupe {
		if v.Target == target {
			v.At = base.Add(-8 * 24 * time.Hour).UnixNano()
			s.Dedupe[k] = v
		}
	}
	if _, code, _ := pipeSend(&s, q, "phone", "phone", req, true, base); code != "" {
		t.Fatalf("expired eviction: %s", code)
	}
}

func TestPipeRemoteRateAndRejectAudit(t *testing.T) {
	d := pipeTestState(t)
	old := pipeNow
	base := time.Now()
	pipeNow = func() time.Time { return base }
	defer func() { pipeNow = old }()
	for i := 0; i < pipeRemoteLimit; i++ {
		got, err := pipeTestServe(t, "phone", `{"v":1,"op":"ping","bad":1}`)
		if err == nil || got["error"] != "bad_request" {
			t.Fatalf("invalid %d: %v %v", i, got, err)
		}
	}
	for i := 0; i < 3; i++ {
		got, err := pipeTestServe(t, "phone", `{"v":1,"op":"ping"}`)
		if err == nil || got["error"] != "rate_limited" {
			t.Fatalf("limit %d: %v %v", i, got, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(d, "pipe", "audit.jsonl"))
	if err != nil || bytes.Count(b, []byte{'\n'}) != 1 {
		t.Fatalf("reject audit flood: %d %v", bytes.Count(b, []byte{'\n'}), err)
	}
	s, err := pipeLoad(filepath.Join(d, "pipe"))
	if err != nil || len(s.RemoteRates["phone"].Calls) != pipeRemoteLimit {
		t.Fatalf("unbounded rate state: %v %v", s.RemoteRates["phone"], err)
	}
	pipeNow = func() time.Time { return base.Add(2 * time.Minute) }
	got, err := pipeTestServe(t, "phone", `{"v":1,"op":"ping"}`)
	if err != nil || got["ok"] != true {
		t.Fatalf("rate recovery: %v %v", got, err)
	}
}

func TestPipeStateSizeAndTempCleanup(t *testing.T) {
	d := pipeTestState(t)
	if _, code := pipeStatus(); code != "" {
		t.Fatal(code)
	}
	p := filepath.Join(d, "pipe")
	if err := pipeSave(p, pipeState{}); err == nil {
		t.Fatal("saved state that pipeLoad would reject")
	}
	tmp := filepath.Join(p, ".state-orphan")
	if err := os.WriteFile(tmp, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, code := pipeStatus(); code != "" {
		t.Fatal(code)
	}
	if _, err := os.Lstat(tmp); !os.IsNotExist(err) {
		t.Fatalf("orphan remains: %v", err)
	}
	target := filepath.Join(d, "untouched")
	if err := os.WriteFile(target, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, tmp); err != nil {
		t.Fatal(err)
	}
	if _, code := pipeStatus(); code != "state_error" {
		t.Fatalf("unsafe temp accepted: %s", code)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "safe" {
		t.Fatalf("followed temp symlink: %q %v", b, err)
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(p, "state.json")
	if err := os.WriteFile(state, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(state, pipeStateLimit+1); err != nil {
		t.Fatal(err)
	}
	if _, code := pipeStatus(); code != "state_error" {
		t.Fatalf("oversize state accepted: %s", code)
	}
}

func TestPipeAuditFourRotations(t *testing.T) {
	d := pipeTestState(t)
	if _, code := pipeStatus(); code != "" {
		t.Fatal(code)
	}
	p := filepath.Join(d, "pipe", "audit.jsonl")
	for i, value := range []string{"current", "one", "two", "three", "four"} {
		name := p
		if i > 0 {
			name = fmt.Sprintf("%s.%d", p, i)
		}
		if err := os.WriteFile(name, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Truncate(p, pipeAuditLimit); err != nil {
		t.Fatal(err)
	}
	if _, code := pipeStatus(); code != "" {
		t.Fatal(code)
	}
	for i, want := range []string{"current", "one", "two", "three"} {
		b, err := os.ReadFile(fmt.Sprintf("%s.%d", p, i+1))
		if err != nil || (i > 0 && string(b) != want) {
			t.Fatalf("rotation %d: %q %v", i+1, b, err)
		}
	}
}
