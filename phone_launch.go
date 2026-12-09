package main

import (
	"bytes"

	"encoding/json"
	"errors"
	"strconv"

	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const phoneJobPrefix = "phone-launch-"
const phoneKind = "phone-launch-v1"

type phoneLaunchReceipt struct {
	RequestID string `json:"request_id,omitempty"`
	OpID      string `json:"op_id,omitempty"`
	Reason    string `json:"reason"`
	JobID     string `json:"job_id,omitempty"`
}

type phoneClaim struct {
	Request string `json:"request"`
	Digest  string `json:"sha256"`
	Key     string `json:"key"`
}

func phoneOpPath(dir, op string) string { return filepath.Join(dir, "op-"+strings.ToLower(op)+".json") }

// phoneWire distinguishes ordinary transport messages from the bounded launch wrapper.
func phoneWire(body []byte) (launchEnvelope, []byte, bool, string) {
	var e launchEnvelope
	raw := bytes.TrimSpace(body)
	if len(raw) == 0 || raw[0] != '{' {
		return e, nil, false, ""
	}
	if len(body) > relayCommissionLimit {
		return e, nil, true, "too_large"
	}
	var header struct {
		Kind string `json:"kind"`
	}
	err := json.Unmarshal(raw, &header)
	if header.Kind != phoneKind && (err == nil || !bytes.Contains(raw, []byte(phoneKind))) {
		return e, nil, false, ""
	}
	if err != nil || !utf8.Valid(raw) || header.Kind != phoneKind {
		return e, nil, true, "invalid_envelope"
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	_, _ = d.Token()
	fields := map[string]json.RawMessage{}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return e, nil, true, "invalid_envelope"
		}
		key, ok := k.(string)
		if !ok || fields[key] != nil || (key != "kind" && key != "envelope" && key != "payload") {
			return e, nil, true, "invalid_envelope"
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return e, nil, true, "invalid_envelope"
		}
		fields[key] = v
	}
	var payload string
	if json.Unmarshal(fields["payload"], &payload) != nil || payload == "" || strings.ContainsRune(payload, 0) {
		return e, nil, true, "invalid_payload"
	}
	if fields["envelope"] == nil {
		return e, nil, true, "unsigned"
	}
	e, err = authDecode(fields["envelope"])
	if err != nil {
		return launchEnvelope{}, nil, true, "invalid_envelope"
	}
	return e, []byte(payload), true, ""
}

type phoneProfile string

const (
	phonePlainProfile       phoneProfile = "plain"
	phoneCommissionProfile  phoneProfile = "phone-commission-v1"
	phoneRelayReaderProfile phoneProfile = "relay-reader-v1"
	phoneCoderProfile       phoneProfile = "carl-epm-coder-v1"
)

// Every structured payload is a typed profile. The ordinary text profile never
// interprets YAML, CLI flags or task directives as launch options.
func parsePhoneProfile(payload []byte) (phoneProfile, error) {
	raw := bytes.TrimSpace(payload)
	if len(raw) == 0 {
		return "", errors.New("empty prompt")
	}
	if raw[0] != '{' {
		return phonePlainProfile, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	open, err := d.Token()
	if err != nil || open != json.Delim('{') || !utf8.Valid(raw) {
		return "", errors.New("invalid profile")
	}
	seen := map[string]bool{}
	values := map[string]string{}
	for d.More() {
		key, err := d.Token()
		field, ok := key.(string)
		if err != nil || !ok || seen[field] || (field != "brief" && field != "kind" && field != "task") {
			return "", errors.New("invalid profile fields")
		}
		seen[field] = true
		var value string
		if err := d.Decode(&value); err != nil {
			return "", err
		}
		values[field] = value
	}
	if close, err := d.Token(); err != nil || close != json.Delim('}') {
		return "", errors.New("invalid profile")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return "", errors.New("trailing profile data")
	}
	switch phoneProfile(values["kind"]) {
	case phoneCommissionProfile:
		if len(seen) == 2 && strings.TrimSpace(values["brief"]) != "" {
			return phoneCommissionProfile, nil
		}
	case phoneRelayReaderProfile:
		if len(seen) == 1 {
			return phoneRelayReaderProfile, nil
		}
	case phoneCoderProfile:
		if len(seen) == 2 && values["task"] == "fizzbuzz-cli-v1" {
			return phoneCoderProfile, nil
		}
	}
	return "", errors.New("invalid profile")
}

func phonePayloadProfile(payload []byte) (bool, error) {
	p, err := parsePhoneProfile(payload)
	return p == phoneCommissionProfile, err
}

func phoneLaunch(body []byte) (phoneLaunchReceipt, bool, error) {
	return admitPhoneLaunch(body, time.Now, phoneLaunchStart)
}

var phoneLaunchStart = startPhoneJob

type phoneStart func(cwd, id string, commission bool) error

func startPhoneJob(cwd, id string, commission bool) error {
	args := []string{"--agent", "carl", "--role", "epm", "--profile", "ollama-epm", "--cwd", cwd, "--name", id, "--prompt-file", filepath.Join(cwd, "prompt.txt")}
	model := strings.TrimSpace(os.Getenv("AGENT_BRIDGE_LAUNCHER_MODEL"))
	if model == "" {
		if snap, err := readLatest(10 * time.Second); err == nil {
			for _, agent := range snap.Agents {
				if agent.Name == "carl" && agent.Provider == "carl" && agent.Model != "" {
					model = agent.Model
					break
				}
			}
		}
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return startJob(args, id)
}

func syncPhoneJob(dir string) error {
	for _, name := range []string{"prompt.txt", "job.json"} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		err = f.Sync()
		f.Close()
		if err != nil {
			return err
		}
	}
	if err := pipeSyncDir(dir); err != nil {
		return err
	}
	return pipeSyncDir(filepath.Dir(dir))
}

func admitPhoneLaunch(body []byte, now func() time.Time, start phoneStart) (r phoneLaunchReceipt, handled bool, err error) {
	e, payload, handled, reason := phoneWire(body)
	r.Reason = reason
	if !handled || reason != "" {
		return r, handled, nil
	}
	if authUUIDPattern.MatchString(e.RequestID) {
		r.RequestID = e.RequestID
	}
	if authUUIDPattern.MatchString(e.OpID) {
		r.OpID = e.OpID
	}
	dir, err := authDir()
	if err != nil {
		r.Reason = "store_error"
		return r, true, err
	}
	// Verification precedes both lookup and consumption. Repeat the time check after
	// taking the cross-process lock in case another start held it through expiry.
	if reason := authCheck(e, payload, "pc", dir, now()); reason != "valid" && reason != "expired" {
		r.Reason = reason
		return r, true, nil
	}
	err = withAuthLock(dir, func() error {
		reason := authCheck(e, payload, "pc", dir, now())
		if reason == "expired" {
			return phoneExpiredReplay(dir, e, &r)
		}
		if reason != "valid" {
			r.Reason = reason
			return nil
		}
		return launchClaimedPhoneJob(dir, e, payload, start, &r)
	})
	if err != nil && r.Reason != "launch_failed" {
		r.Reason = "store_error"
	}
	return r, true, err
}

func phoneReadClaim(path string) (phoneClaim, bool, error) {
	var c phoneClaim
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return c, false, nil
	}
	if err != nil {
		return c, false, err
	}
	if json.Unmarshal(b, &c) != nil || !authUUIDPattern.MatchString(c.Request) || !authKeyIDPattern.MatchString(c.Key) || !authKeyIDPattern.MatchString(c.Digest) {
		return c, false, errors.New("invalid phone claim")
	}
	return c, true, nil
}

func launchClaimedPhoneJob(dir string, e launchEnvelope, payload []byte, start phoneStart, r *phoneLaunchReceipt) error {
	commission, err := phonePayloadProfile(payload)
	if err != nil {
		r.Reason = "invalid_payload"
		return nil
	}
	seen, err := authReplays(dir)
	if err != nil {
		return err
	}
	for op := range seen {
		if strings.EqualFold(op, e.OpID) {
			r.Reason = "replayed"
			return nil
		}
	}
	req := strings.ToLower(e.RequestID)
	claim := phoneClaim{req, e.LaunchSHA256, e.KeyID}
	opPath := phoneOpPath(dir, e.OpID)
	old, opExists, err := phoneReadClaim(opPath)
	if err != nil {
		return err
	}
	if opExists && old != claim {
		r.Reason = "replayed"
		return nil
	}
	reqFile := "request-" + req + ".json"
	old, reqExists, err := phoneReadClaim(filepath.Join(dir, reqFile))
	if err != nil {
		return err
	}
	if reqExists && old != claim {
		r.Reason = "request_conflict"
		return nil
	}
	if !reqExists {
		if err := authSave(dir, reqFile, claim); err != nil {
			return err
		}
	}
	if !opExists {
		if err := authSave(dir, filepath.Base(opPath), claim); err != nil {
			return err
		}
	}
	id := phoneJobPrefix + req
	cwd := filepath.Join(dir, "requests", req)
	if err := os.MkdirAll(cwd, 0700); err != nil {
		return err
	}
	if err := relayCommissionInput(filepath.Join(cwd, "prompt.txt"), payload); err != nil {
		return err
	}
	j, err := readJob(id)
	// A confirmed dispatch survives registry retirement; never recreate that job.
	completedFile := "dispatched-" + req + ".json"
	confirmed, doneErr := phoneDispatchConfirmed(dir, claim)
	if doneErr != nil {
		return doneErr
	}
	if os.IsNotExist(err) && confirmed {
		r.Reason = "replayed"
		r.JobID = id
		return nil
	}
	if os.IsNotExist(err) && !confirmed {
		startErr := start(cwd, id, commission)
		j, err = readJob(id)
		if err != nil || startErr != nil {
			r.Reason = "launch_failed"
			return errors.New("phone job creation failed")
		}
		r.Reason = "launched"
	} else if err != nil {
		return errors.New("phone job registry unavailable")
	} else {
		r.Reason = "replayed"
	}
	if !matchesPhoneJob(j, dir, claim) {
		r.Reason = "store_error"
		return errors.New("phone job registry mismatch")
	}
	if r.Reason == "replayed" && phoneNeedsResume(j) {
		if err := phoneResume(j); err != nil {
			r.Reason = "launch_failed"
			return errors.New("phone job recovery failed")
		}
	}
	if !confirmed {
		if err := authSave(dir, completedFile, claim); err != nil {
			return err
		}
	}
	r.JobID = id
	return nil
}

func matchesPhoneJob(j Job, dir string, c phoneClaim) bool {
	id := phoneJobPrefix + c.Request
	return j.ID == id && j.Name == id && j.Agent == "carl" && j.Role == "epm" && j.Sandbox == "read-only" && j.Cwd == filepath.Join(dir, "requests", c.Request) && j.PhoneLaunchSHA256 == c.Digest
}

func phoneNeedsResume(j Job) bool {
	if j.Status == "queued" {
		return true
	}
	return (j.PhoneProfile == phoneRelayReaderProfile || j.PhoneProfile == phoneCoderProfile) &&
		(j.Status == "starting" || j.Status == "running") && !alive(j.WorkerPID, j.WorkerStart)
}

func phoneDispatchConfirmed(dir string, c phoneClaim) (bool, error) {
	saved, exists, err := phoneReadClaim(filepath.Join(dir, "dispatched-"+c.Request+".json"))
	if err != nil || !exists {
		return false, err
	}
	if saved != c {
		return false, errors.New("phone dispatch receipt mismatch")
	}
	return true, nil
}

func phoneExpiredReplay(dir string, e launchEnvelope, r *phoneLaunchReceipt) error {
	r.Reason = "expired"
	c, ok, err := phoneReadClaim(phoneOpPath(dir, e.OpID))
	if err != nil {
		return err
	}
	if !ok || c != (phoneClaim{strings.ToLower(e.RequestID), e.LaunchSHA256, e.KeyID}) {
		return nil
	}
	confirmed, err := phoneDispatchConfirmed(dir, c)
	if err != nil {
		return err
	}
	id := phoneJobPrefix + c.Request
	j, err := readJob(id)
	if os.IsNotExist(err) {
		if confirmed {
			r.Reason = "replayed"
			r.JobID = id
		}
		return nil
	}
	if err != nil {
		return err
	}
	if !matchesPhoneJob(j, dir, c) {
		return errors.New("phone job registry mismatch")
	}
	if phoneNeedsResume(j) && !confirmed {
		return nil
	}
	r.Reason = "replayed"
	r.JobID = j.ID
	return nil
}

var phoneResume = dispatchPhoneWorker

// systemd serializes submissions to the stable unit. In direct mode the worker
// lock and durable queued -> starting transition arbitrate competing deliveries.
func dispatchPhoneWorker(j Job) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if j.Launcher == "direct" {
		dispatchDir := j.Cwd
		if strings.HasPrefix(j.ID, phoneCoderChildPrefix) {
			dispatchDir, err = jobDir(j.ID)
			if err != nil {
				return err
			}
		}
		// A queued job can outlive its unit/session. Reuse a live direct
		// dispatch when its PID and kernel start time still match.
		var pending struct {
			PID   int
			Start string
		}
		b, readErr := os.ReadFile(filepath.Join(dispatchDir, "direct-dispatch.json"))
		if readErr == nil {
			if err := json.Unmarshal(b, &pending); err != nil {
				return err
			}
			if alive(pending.PID, pending.Start) {
				return nil
			}
		} else if !os.IsNotExist(readErr) {
			return readErr
		}
		cmd := exec.Command(self, "_worker", j.ID)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return err
		}
		pending.PID = cmd.Process.Pid
		pending.Start = processStart(pending.PID)
		err = authSave(dispatchDir, "direct-dispatch.json", pending)
		releaseErr := cmd.Process.Release()
		if err != nil {
			return err
		}
		return releaseErr
	}
	if j.Launcher != "systemd" {
		return errors.New("unknown phone job launcher")
	}
	rootDir, err := root()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	unit := "agent-bridge-" + j.ID
	managerEnv, err := phoneManagerEnv()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "systemd-run", "--user", "--quiet", "--collect", "--service-type=exec", "--unit="+unit, "--setenv=AGENT_BRIDGE_STATE_DIR="+rootDir, self, "_worker", j.ID)
	cmd.Env = managerEnv
	if err := cmd.Run(); err != nil {
		fresh, readErr := readJob(j.ID)
		if readErr == nil && fresh.Status != "queued" {
			return nil
		}
		statusCmd := exec.CommandContext(ctx, "systemctl", "--user", "show", "-p", "ActiveState", "--value", unit+".service")
		statusCmd.Env = managerEnv
		state, e := statusCmd.Output()
		if e == nil && (strings.TrimSpace(string(state)) == "active" || strings.TrimSpace(string(state)) == "activating") {
			return nil
		}
		return errors.New("phone worker dispatch failed")
	}
	return nil
}

// A forced command from the dedicated sshd does not receive a PAM session
// environment. Derive the conventional per-UID runtime directory locally.
func phoneManagerEnv() ([]string, error) {
	env := os.Environ()
	if os.Getenv("XDG_RUNTIME_DIR") != "" || os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return env, nil
	}
	uid := os.Getuid()
	path := filepath.Join("/run/user", strconv.Itoa(uid))
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || info.Mode().Perm() != 0700 || stat.Uid != uint32(uid) {
		return nil, errors.New("unsafe user runtime directory")
	}
	return append(env, "XDG_RUNTIME_DIR="+path), nil
}

func withPhoneWorker(id string, run func(string) error) error {
	dir, err := jobDir(id)
	if err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "phone-worker.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil
		}
		return err
	}
	j, err := readJob(id)
	if err != nil {
		return err
	}
	if !phoneNeedsResume(j) {
		return nil
	}
	return run(id)
}
