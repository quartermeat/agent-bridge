package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const phoneCoderChildPrefix = "phone-coder-"
const phoneCommissionRequest = "5e2f8a41-9c3d-4b7e-a6f0-1d8c2b9e7a53"
const phoneCoderPrompt = "Role: coding worker\nImplement only a Go FizzBuzz CLI in this fresh disposable repository. Accept one positive integer N as a positional argument; print one line per integer from 1 to N, replacing multiples of 3 with Fizz, 5 with Buzz, and both with FizzBuzz. Add meaningful Go unit tests for ordinary and invalid input. Use only the standard library. Write only go.mod, main.go, and main_test.go. If tooling is available, run go test ./..., go vet ./..., and go build -o /dev/null .; the host independently runs all checks. Do not commit, add a remote, access network resources, or touch host files. Report the actual checks and files.\n"

// This is a delivery record, not a source of launch authority. The request_id
// is the commissioning thread; signed_request_id identifies this new admission.
type phoneProgress struct {
	Kind              string            `json:"kind"`
	RequestID         string            `json:"request_id"`
	CommissionRequest string            `json:"commission_request_id"`
	SignedRequest     string            `json:"signed_request_id"`
	ParentJob         string            `json:"parent_job_id"`
	ChildStatus       string            `json:"child_status,omitempty"`
	ChildJob          string            `json:"child_job_id,omitempty"`
	Profile           phoneProfile      `json:"profile"`
	Stage             string            `json:"stage"`
	Verified          bool              `json:"verified"`
	Status            string            `json:"status,omitempty"`
	Summary           string            `json:"summary,omitempty"`
	Checks            map[string]string `json:"checks,omitempty"`
	Files             []string          `json:"files,omitempty"`
	View              any               `json:"view,omitempty"`
	Error             string            `json:"error,omitempty"`
}

func sendPhoneProgress(p phoneProgress) string {
	b, err := json.Marshal(p)
	if err != nil || len(b) > pipeBodyLimit {
		return "bad_progress"
	}
	return queuePhoneProgress(p.ParentJob, p.Stage, b)
}

func queuePhoneProgress(parent, stage string, b []byte) string {
	h := sha256.Sum256([]byte(parent + "\x00" + stage))
	id := fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
	_, code := pipeExecuteLocal("phone", "pc", pipeRequest{V: 1, Op: "send", ID: id, Body: string(b)})
	return code
}

func phoneSafeSummary(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > 240 {
		r = r[:240]
	}
	return string(r)
}

func runConfinedPhoneJob(j *Job, profile phoneProfile, events io.Writer) error {
	if j.PhoneProfile != profile || j.Agent != "carl" || j.Role != "epm" || j.Sandbox != "read-only" {
		return errors.New("phone job profile mismatch")
	}
	j.Status = "running"
	if err := writeJob(*j); err != nil {
		return err
	}
	req := strings.TrimPrefix(j.ID, phoneJobPrefix)
	p := phoneProgress{Kind: "phone-profile-status-v1", RequestID: phoneCommissionRequest, CommissionRequest: phoneCommissionRequest, SignedRequest: req, ParentJob: j.ID, Profile: profile, Stage: "accepted", Status: "running"}
	dir, err := jobDir(j.ID)
	if err != nil {
		return err
	}
	if final, readErr := os.ReadFile(filepath.Join(dir, "phone-final.json")); readErr == nil {
		return finishPhoneProgress(j, events, final)
	} else if !os.IsNotExist(readErr) {
		return readErr
	}
	delivery := []string{}
	send := func(stage string) {
		p.Stage = stage
		if code := sendPhoneProgress(p); code != "" {
			delivery = append(delivery, stage+":"+code)
		}
		b, _ := json.Marshal(p)
		fmt.Fprintln(events, string(b))
	}
	send("accepted")
	base, err := ollamaBase()
	if profile == phoneCoderProfile {
		childID := phoneCoderChildPrefix + req
		child, readErr := readJob(childID)
		if readErr == nil {
			p.ChildJob = childID
			// Recover any interrupted child even if the model is unavailable.
			if child.Status == "starting" || child.Status == "running" {
				child, readErr = reconcilePhoneChild(childID)
			}
			if readErr == nil {
				p.ChildStatus = child.Status
				if child.Error == "coder_interrupted" {
					p.ChildStatus = "interrupted"
					err = errors.New(child.Error)
				}
			}
		}
		if readErr != nil && !os.IsNotExist(readErr) {
			err = readErr
		}
	}
	if err == nil {
		limit, _ := time.ParseDuration(j.TimeLimit)
		if limit <= 0 {
			limit = 30 * time.Minute
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		var run phoneCarlRun
		run = phoneCarlRun{Base: base, Model: j.Model, JobID: j.ID, Profile: string(profile)}
		if profile == phoneRelayReaderProfile {
			run.System = "You are Carl, a read-only phone relay reader. Use the two provided zero-argument tools to inspect recent inbound relay history, pending intake tickets, and pending pipe messages for the named phone peer. Summarize only safe metadata; do not infer or request launch authority."
			run.User = "Check recent inbound relay history, pending relay intake, and pending pipe messages for phone. Report any absent count as unavailable. A count of zero is valid only when explicitly present in the tool result. Give a concise status with counts and identifiers."
			view, viewErr := readPhoneViews()
			readRelay, readPipe := false, false
			run.Tools = map[string]func(context.Context) (string, error){
				"read_relay": func(context.Context) (string, error) {
					readRelay = true
					if viewErr != nil {
						return "", viewErr
					}
					b, _ := json.Marshal(view.Relay)
					return string(b), nil
				},
				"read_pipe": func(context.Context) (string, error) {
					readPipe = true
					if viewErr != nil {
						return "", viewErr
					}
					b, _ := json.Marshal(view.Pipe)
					return string(b), nil
				},
			}
			var usage TokenUsage
			_, usage, err = runPhoneCarl(ctx, run)
			j.Usage = &usage
			if err == nil && (!readRelay || !readPipe) {
				err = errors.New("Carl did not inspect both phone views")
			}
			if err == nil {
				p.Summary = view.summary()
				p.View = view
			}
		} else if profile == phoneCoderProfile {
			run.System = "You are Carl, a confined EPM. Call start_one_coder exactly once. It launches one fixed supervised FizzBuzz coding task and blocks for actual checks. Then summarize only the verified tool result. You have no shell, file, general delegation, or host tools."
			run.User = "Delegate the fixed fizzbuzz-cli-v1 task once, await its verified result, and summarize the checks and files for the phone."
			started := false
			var coderErr error
			run.Tools = map[string]func(context.Context) (string, error){
				"start_one_coder": func(context.Context) (string, error) {
					started = true
					coderErr = supervisePhoneCoder(j, &p, send)
					status := "verified"
					if coderErr != nil {
						status = "failed"
					}
					b, _ := json.Marshal(struct {
						Status string            `json:"status"`
						Checks map[string]string `json:"checks"`
						Files  []string          `json:"files"`
					}{status, p.Checks, p.Files})
					return string(b), nil
				},
			}
			var summary string
			var usage TokenUsage
			summary, usage, err = runPhoneCarl(ctx, run)
			j.Usage = &usage
			if err == nil {
				p.Summary = phoneSafeSummary(summary)
			}
			if err == nil && !started {
				err = errors.New("Carl did not delegate")
			}
			if err == nil && coderErr != nil {
				err = coderErr
			}
			if err == nil && !p.Verified {
				err = errors.New("coder not verified")
			}
		} else {
			err = errors.New("unsupported phone profile")
		}
	}
	if err != nil {
		p.Status, p.Error, p.Verified = "failed", "profile_failed", false
		if p.ChildStatus == "interrupted" {
			p.Error = "coder_interrupted"
		}
		j.Status, j.Error = "failed", err.Error()
	} else {
		p.Status, p.Verified = "completed", true
		j.Status = "completed"
	}
	if len(delivery) != 0 {
		p.Status, p.Verified, p.Error = "delivery_failed", false, "phone_progress_delivery_failed"
		j.Status, j.Error = "failed", "phone progress delivery failed"
	}
	p.Stage = "final"
	if err := authSave(dir, "phone-final.json", p); err != nil {
		return err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return finishPhoneProgress(j, events, raw)
}

// Keep the original bytes so recovery can enqueue exactly the same final
// receipt even after a crash between queueing and recording job completion.
func finishPhoneProgress(j *Job, events io.Writer, raw []byte) error {
	var p phoneProgress
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if p.ParentJob != j.ID || p.Profile != j.PhoneProfile || p.Stage != "final" {
		return errors.New("invalid phone final checkpoint")
	}
	if code := queuePhoneProgress(j.ID, "final", raw); code != "" {
		p.Status, p.Error, p.Verified = "delivery_failed", "phone_progress_delivery_failed", false
		j.Error = "phone progress delivery failed: " + code
		raw, _ = json.Marshal(p)
	}
	fmt.Fprintln(events, string(raw))
	if err := os.WriteFile(j.ResultPath, append(raw, '\n'), 0600); err != nil {
		return err
	}
	j.Status = "failed"
	if p.Verified && p.Status == "completed" {
		j.Status = "completed"
		j.Error = ""
	} else if j.Error == "" {
		j.Error = p.Error
	}
	dir, err := jobDir(j.ID)
	if err != nil {
		return err
	}
	j.UpdatedAt = time.Now().UTC()
	if err := authSave(dir, "job.json", j); err != nil {
		return err
	}
	if j.Status == "failed" {
		return errors.New(j.Error)
	}
	return nil
}

type phoneViews struct {
	Relay map[string]any `json:"relay"`
	Pipe  map[string]any `json:"pipe"`
}

// Render the same numeric observations delivered to Carl and the phone.
func (v phoneViews) summary() string {
	count := func(fields map[string]any, key string) string {
		if n, ok := fields[key].(int); ok {
			return fmt.Sprint(n)
		}
		return "unavailable"
	}
	return fmt.Sprintf("Recent inbound relay messages: %s. Pending relay intake: %s. Pending phone pipe messages: %s.", count(v.Relay, "recent_count"), count(v.Relay, "pending_count"), count(v.Pipe, "pending_count"))
}

// Expose only validated identifiers, times and counts for the named phone peer.
// Never pass bodies, paths, relay error text or signed envelopes to Carl.
func readPhoneViews() (phoneViews, error) {
	var v phoneViews
	path, err := relayStatePath()
	if err != nil {
		return v, err
	}
	s, err := readRelayState(path)
	if err != nil && !os.IsNotExist(err) {
		return v, err
	}
	relay := map[string]any{"state": "unavailable"}
	if err == nil {
		ids := make([]string, 0, 20)
		count := 0
		for _, m := range s.Messages {
			if id := relayIntakeID(m); id != "" {
				count++
				if len(ids) < 20 {
					ids = append(ids, id)
				}
			}
		}
		relay = map[string]any{"checked_at": s.CheckedAt, "last_success": s.LastSuccess, "recent_count": count, "recent_ids": ids, "has_error": s.Error != ""}
	}
	intake, err := relayIntakeRead(filepath.Join(filepath.Dir(path), "intake.json"))
	if err == nil {
		count := 0
		for _, ticket := range intake.Tickets {
			switch ticket.State {
			case "received", "receipt_pending", "notify_pending", "owner_wait", "offer_pending", "offered", "fallback_pending":
				count++
			case "claimed", "informational", "completed":
			default:
				return v, errors.New("unknown relay intake state")
			}
		}
		relay["pending_count"] = count
	} else if !os.IsNotExist(err) {
		return v, err
	}
	v.Relay = relay
	r, err := root()
	if err != nil {
		return v, err
	}
	statePath := filepath.Join(r, "pipe", "state.json")
	if err := pipeCheckDir(filepath.Dir(statePath)); err != nil && !os.IsNotExist(err) {
		return v, err
	}
	if err := pipeCheckFile(statePath); err != nil && !os.IsNotExist(err) {
		return v, err
	}
	state, err := pipeLoad(filepath.Dir(statePath))
	if err != nil {
		return v, err
	}
	type item struct {
		ID string `json:"id"`
		At string `json:"at"`
	}
	items := make([]item, 0, 20)
	count := 0
	if q := state.Peers["phone"]; q != nil {
		for _, m := range q.Inbound {
			if !pipeUUIDRE.MatchString(m.ID) {
				continue
			}
			count++
			if len(items) < 20 {
				at := m.At
				if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
					at = ""
				}
				items = append(items, item{m.ID, at})
			}
		}
	}
	v.Pipe = map[string]any{"pending_count": count, "pending": items}
	return v, nil
}

// This observer is outside Carl's model loop. A slow model turn cannot suppress
// coder_started/running/final status once the fixed start callback has fired.
func supervisePhoneCoder(parent *Job, p *phoneProgress, send func(string)) error {
	req := strings.TrimPrefix(parent.ID, phoneJobPrefix)
	childID := phoneCoderChildPrefix + req
	p.ChildJob = childID
	child, err := ensurePhoneCoder(parent, childID)
	if err != nil {
		return err
	}
	if child.Status == "queued" {
		if err := phoneCoderDispatch(child); err != nil {
			return fmt.Errorf("coder dispatch: %w", err)
		}
	}
	limit, _ := time.ParseDuration(parent.TimeLimit)
	if limit <= 0 {
		limit = 30 * time.Minute
	}
	deadline := time.Now().Add(limit)
	runningObserved := false
	for time.Now().Before(deadline) {
		child, err = readJob(childID)
		if err != nil {
			return err
		}
		if (child.Status == "starting" || child.Status == "running") && !alive(child.WorkerPID, child.WorkerStart) {
			child, err = reconcilePhoneChild(child.ID)
			if err != nil {
				return err
			}
		}
		p.ChildStatus = child.Status
		if child.Status == "running" && !runningObserved && alive(child.WorkerPID, child.WorkerStart) && alive(child.CodexPID, child.CodexStart) {
			p.Status = "running"
			send("running")
			runningObserved = true
		}
		if phoneTerminalStatus(child.Status) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !phoneTerminalStatus(child.Status) {
		stopPhoneChild(child)
		return errors.New("coder timeout")
	}
	if child.Status != "completed" {
		if child.Error == "coder_interrupted" {
			p.ChildStatus = "interrupted"
		}
		return fmt.Errorf("coder ended %s", p.ChildStatus)
	}
	files, err := inspectPhoneCoderFiles(child.Cwd)
	if err != nil {
		return err
	}
	p.Files = files
	p.Checks, err = phoneCoderVerify(child.Cwd)
	if err != nil {
		return err
	}
	p.Status, p.Verified = "verified", true
	send("verified")
	return nil
}

var phoneCoderDispatch = dispatchPhoneWorker
var phoneCoderVerify = verifyPhoneFizzBuzz

// The worker holds this same lock through its final registry write. Refresh
// under lock so that a worker exiting normally always keeps its final state.
func reconcilePhoneChild(id string) (Job, error) {
	dir, err := jobDir(id)
	if err != nil {
		return Job{}, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "phone-worker.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return Job{}, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return readJob(id)
		}
		return Job{}, err
	}
	j, err := readJob(id)
	if err != nil {
		return j, err
	}
	if j.ID != id || !strings.HasPrefix(id, phoneCoderChildPrefix) || j.Agent != "codex" || j.SpawnedBy == nil || j.SpawnedBy.AgentID != phoneJobPrefix+strings.TrimPrefix(id, phoneCoderChildPrefix) {
		return j, errors.New("invalid interrupted child identity")
	}
	if (j.Status != "starting" && j.Status != "running") || alive(j.WorkerPID, j.WorkerStart) {
		return j, nil
	}
	if alive(j.CodexPID, j.CodexStart) {
		if err := syscall.Kill(-j.CodexPID, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return j, err
		}
	}
	j.Status, j.Error = "failed", "coder_interrupted"
	j.UpdatedAt = time.Now().UTC()
	if err := authSave(dir, "result.txt", map[string]string{"status": j.Status, "error": j.Error}); err != nil {
		return j, err
	}
	return j, authSave(dir, "job.json", j)
}

func sendPhoneChildStage(j Job, stage string) error {
	req := strings.TrimPrefix(j.ID, phoneCoderChildPrefix)
	p := phoneProgress{Kind: "phone-profile-status-v1", RequestID: phoneCommissionRequest, CommissionRequest: phoneCommissionRequest, SignedRequest: req, ParentJob: phoneJobPrefix + req, ChildJob: j.ID, Profile: phoneCoderProfile, Stage: stage, Status: j.Status, ChildStatus: j.Status}
	if code := sendPhoneProgress(p); code != "" {
		return fmt.Errorf("phone stage %s delivery: %s", stage, code)
	}
	return nil
}

func extractPhoneCoderResult(j Job) error {
	var last string
	err := scanJSONLines(j.EventsPath, func(line []byte) {
		var event struct {
			Type string
			Item struct{ Type, Text string }
		}
		if json.Unmarshal(line, &event) == nil && event.Type == "item.completed" && event.Item.Type == "agent_message" {
			last = event.Item.Text
		}
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(last) == "" {
		return errors.New("Codex returned no final result")
	}
	return os.WriteFile(j.ResultPath, []byte(last), 0600)
}

func phoneTerminalStatus(status string) bool {
	switch status {
	case "completed", "failed", "halted", "stopped", "violation":
		return true
	}
	return false
}

func stopPhoneChild(j Job) {
	if alive(j.CodexPID, j.CodexStart) {
		_ = syscall.Kill(-j.CodexPID, syscall.SIGTERM)
	}
	if alive(j.WorkerPID, j.WorkerStart) {
		_ = syscall.Kill(j.WorkerPID, syscall.SIGTERM)
	}
}

func ensurePhoneCoder(parent *Job, id string) (Job, error) {
	dir, err := jobDir(id)
	if err != nil {
		return Job{}, err
	}
	repo := filepath.Join(parent.Cwd, id)
	if child, err := readJob(id); err == nil {
		if child.Cwd != repo || child.Agent != "codex" || child.Role != "coder" || child.Sandbox != "workspace-write" || !child.NetworkDisabled || child.SpawnedBy == nil || child.SpawnedBy.AgentID != parent.ID || child.PhoneLaunchSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(phoneCoderPrompt))) {
			return Job{}, errors.New("existing coder job mismatch")
		}
		return child, nil
	} else if !os.IsNotExist(err) {
		return Job{}, err
	}
	if err := os.Mkdir(repo, 0700); err != nil && !os.IsExist(err) {
		return Job{}, err
	}
	if info, err := os.Lstat(repo); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return Job{}, errors.New("unsafe coder repository")
	}
	if _, err := os.Stat(filepath.Join(repo, ".git")); os.IsNotExist(err) {
		cmd := exec.Command("git", "init", "-q", "--template=", "--initial-branch=main", repo)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
		if err := cmd.Run(); err != nil {
			return Job{}, fmt.Errorf("git init: %w", err)
		}
	} else if err != nil {
		return Job{}, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Job{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "prompt.txt"), []byte(phoneCoderPrompt), 0600); err != nil {
		return Job{}, err
	}
	launcher := "systemd"
	if os.Getenv("AGENT_BRIDGE_LAUNCH_MODE") == "direct" {
		launcher = "direct"
	}
	child := Job{ID: id, Name: "phone-fizzbuzz-coder", Agent: "codex", Role: "coder", Profile: "codex-quick", Model: "gpt-6-sol", Effort: "low", TimeLimit: "20m", Depth: parent.Depth + 1, SpawnedBy: &Spawner{AgentID: parent.ID, Provider: "carl"}, Cwd: repo, Sandbox: "workspace-write", NetworkDisabled: true, Launcher: launcher, Status: "queued", CreatedAt: time.Now().UTC(), EventsPath: filepath.Join(dir, "events.jsonl"), StderrPath: filepath.Join(dir, "stderr.log"), ResultPath: filepath.Join(dir, "result.txt"), PhoneLaunchSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(phoneCoderPrompt)))}
	if err := writeJob(child); err != nil {
		return Job{}, err
	}
	if err := syncPhoneJob(dir); err != nil {
		return Job{}, err
	}
	return child, nil
}

func inspectPhoneCoderFiles(repo string) ([]string, error) {
	entries, err := os.ReadDir(repo)
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{".git": true, "go.mod": true, "main.go": true, "main_test.go": true}
	files := []string{}
	for _, entry := range entries {
		if !allowed[entry.Name()] || entry.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("coder wrote unexpected file %q", entry.Name())
		}
		if entry.Name() == ".git" {
			if !entry.IsDir() {
				return nil, errors.New("invalid coder repository")
			}
			continue
		}
		if !entry.Type().IsRegular() {
			return nil, fmt.Errorf("unsafe coder file %q", entry.Name())
		}
		files = append(files, entry.Name())
	}
	sort.Strings(files)
	if len(files) != 3 {
		return nil, errors.New("coder did not produce all required files")
	}
	return files, nil
}
