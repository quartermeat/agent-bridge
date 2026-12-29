package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Job struct {
	PhoneLaunchSHA256 string       `json:"phone_launch_sha256,omitempty"`
	PhoneProfile      phoneProfile `json:"phone_profile,omitempty"`
	NetworkDisabled   bool         `json:"network_disabled,omitempty"`

	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Provider         string            `json:"provider,omitempty"`
	Agent            string            `json:"agent"`
	Role             string            `json:"role"`
	Profile          string            `json:"profile,omitempty"`
	ProfileSelection *ProfileSelection `json:"profile_selection,omitempty"`
	Model            string            `json:"model,omitempty"`
	Effort           string            `json:"effort,omitempty"`
	TimeLimit        string            `json:"time_limit,omitempty"`
	Substitution     string            `json:"substitution,omitempty"`
	FallbackFor      string            `json:"fallback_for,omitempty"`
	Depth            int               `json:"depth"`
	SpawnedBy        *Spawner          `json:"spawned_by"`
	RequestedBy      *Spawner          `json:"requested_by,omitempty"`
	SessionID        string            `json:"session_id,omitempty"`
	Cwd              string            `json:"cwd"`
	Sandbox          string            `json:"sandbox"`
	Launcher         string            `json:"launcher"`
	Status           string            `json:"status"`
	CreatedAt        time.Time         `json:"created_at"`
	UpdatedAt        time.Time         `json:"updated_at"`
	WorkerPID        int               `json:"worker_pid,omitempty"`
	WorkerStart      string            `json:"worker_start,omitempty"`
	CodexPID         int               `json:"codex_pid,omitempty"`
	CodexStart       string            `json:"codex_start,omitempty"`
	ExitCode         *int              `json:"exit_code,omitempty"`
	Error            string            `json:"error,omitempty"`
	EventsPath       string            `json:"events_path"`
	StderrPath       string            `json:"stderr_path"`
	ResultPath       string            `json:"result_path"`
	ContextFiles     []string          `json:"context_files,omitempty"`
	Usage            *TokenUsage       `json:"usage,omitempty"`
	Violations       []string          `json:"violations,omitempty"`
	Halt             *Halt             `json:"halt,omitempty"`
	AcknowledgedAt   *time.Time        `json:"acknowledged_at,omitempty"`
	NumCtx           int               `json:"num_ctx,omitempty"`
	NumThread        int               `json:"num_thread,omitempty"`
	NumPredict       int               `json:"num_predict,omitempty"`
	Think            *bool             `json:"think,omitempty"`
	KeepAlive        string            `json:"keep_alive,omitempty"`
	MaxRounds        int               `json:"max_rounds,omitempty"`
	Tools            string            `json:"tools,omitempty"`
}

type Spawner struct {
	AgentID   string `json:"agent_id"`
	Provider  string `json:"provider"`
	SessionID string `json:"session_id,omitempty"`
}

func main() {
	if err := runAs(os.Args[0], os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runAs(executable string, args []string) error {
	if filepath.Base(executable) == "carl" {
		if len(args) > 0 && args[0] == "speak" {
			if err := refuseWorkerCommand(args); err != nil {
				return err
			}
			return carlSpeak(args[1:])
		}
		if len(args) > 0 && args[0] == "desktop" {
			return carlDesktopCommand(args[1:], os.Stdout)
		}
		if len(args) > 0 && args[0] == "gui" {
			return carlGUICommand(args[1:], os.Stdout)
		}
		if len(args) > 0 && args[0] == "system-check" {
			return systemCheckCommand(args[1:], os.Stdout)
		}
		if len(args) > 0 && args[0] == "audit" {
			return carlAudit(args[1:])
		}
		if len(args) > 0 && args[0] == "perf" {
			return carlPerf(args[1:], os.Stdout)
		}
		if len(args) > 0 && args[0] == "attention" {
			return carlAttentionCommand(args[1:], os.Stdout)
		}
		if err := refuseWorkerLaunch(false); err != nil {
			return err
		}
		return localHarnessCommandNamed("carl", args)
	}
	return run(args)
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: agent-bridge start|auth|nudge|request|request-status|launcher|local-model|local-queue|schedule|telegram|relay|pipe|approvals|approve|deny|ask|list|show|wait|ack|stop|snapshot|latest|watch|daemon|speak|voice|voice-log|crewmate|captain|explorer|game-supervisor|explorer-mcp|captain-overlay|input|input-guard")
	}
	if err := refuseWorkerCommand(args); err != nil {
		return err
	}
	switch args[0] {
	case "auth":
		return authCommand(args[1:])
	case "start":
		return start(args[1:])
	case "nudge":
		return nudgeCommand(args[1:])
	case "local":
		if err := refuseWorkerLaunch(false); err != nil {
			return err
		}
		return localHarnessCommand(args[1:])
	case "request":
		if err := refuseWorkerLaunch(true); err != nil {
			return err
		}
		return requestCommand(args[1:])
	case "request-status":
		return requestStatusCommand(args[1:])
	case "launcher":
		return launcherCommand(args[1:])
	case "local-model":
		return localModelCommand(args[1:])
	case "local-queue":
		return localQueueCommand(args[1:])
	case "schedule":
		if len(args) > 1 && (args[1] == "add" || args[1] == "run") {
			if err := refuseWorkerLaunch(false); err != nil {
				return err
			}
		}
		return scheduleCommand(args[1:])
	case "telegram":
		return telegramCommand(args[1:])
	case "relay":
		return relayCommand(args[1:], os.Stdout)
	case "pipe":
		return pipeCommand(args[1:])
	case "approvals":
		return combinedApprovalsCommand(args[1:])
	case "approve", "deny":
		if len(args) == 2 && strings.HasPrefix(args[1], "schedule-") {
			return scheduleResolve(args[0], args[1])
		}
		return resolveApprovalCommand(args[0], args[1:])
	case "ask":
		if err := refuseWorkerLaunch(false); err != nil {
			return err
		}
		return ask(args[1:])
	case "list":
		return list(args[1:])
	case "show":
		return show(args[1:])
	case "wait":
		return wait(args[1:])
	case "ack":
		return ack(args[1:])
	case "stop":
		return stop(args[1:])
	case "snapshot":
		return snapshotCommand(args[1:])
	case "latest":
		return latestCommand(args[1:])
	case "watch":
		return watchCommand(args[1:])
	case "daemon":
		return daemonCommand(args[1:])
	case "speak":
		return speak(args[1:])
	case "voice":
		return voiceCommand(args[1:])
	case "voice-log":
		return voiceLogCommand(args[1:])
	case "crewmate":
		return crewmateEntry(args[1:])
	case "crewmate-mcp":
		// Hidden: launched by Claude Code for read-only StarRupture tools.
		return crewmateMCPCommand(args[1:])
	case "captain":
		return captainCommand(args[1:])
	case "explorer":
		return explorerCommand(args[1:])
	case "game-supervisor":
		return gameSupervisorCommand(args[1:])
	case "explorer-mcp":
		return explorerMCPCommand(args[1:])
	case "input":
		return inputCommand(args[1:])
	case "input-guard":
		return inputGuardCommand(args[1:])
	case "captain-overlay":
		return captainOverlayCommand(args[1:])
	case "captain-mcp":
		return captainMCPCommand(args[1:])
	case "voice-approval-mcp":
		// Hidden: launched by Claude Code as the voice permission-prompt tool.
		return voiceApprovalMCPCommand(args[1:])
	case "_worker":
		if len(args) != 2 {
			return errors.New("worker needs a job ID")
		}
		return worker(args[1])
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func root() (string, error) {
	if override := os.Getenv("AGENT_BRIDGE_STATE_DIR"); override != "" {
		return override, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "agent-bridge"), nil
}

func jobDir(id string) (string, error) {
	if len(id) == 0 || strings.ContainsAny(id, `/\.`) {
		return "", errors.New("invalid job ID")
	}
	r, err := root()
	if err != nil {
		return "", err
	}
	return filepath.Join(r, "jobs", id), nil
}

func readJob(id string) (Job, error) {
	dir, err := jobDir(id)
	if err != nil {
		return Job{}, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "job.json"))
	if err != nil {
		return Job{}, err
	}
	var j Job
	err = json.Unmarshal(b, &j)
	if j.Agent == "" {
		j.Agent = "codex"
	}
	if j.Role == "" {
		j.Role = "coder"
	}
	return j, err
}

func writeJob(j Job) error {
	dir, err := jobDir(j.ID)
	if err != nil {
		return err
	}
	j.UpdatedAt = time.Now().UTC()
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "job.json.tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "job.json"))
}

// acknowledgeHalt serializes read/modify/write across monitor processes and
// manual acknowledgements. A halted job has no active worker writing its record.
func acknowledgeHalt(id string) (Job, error) {
	dir, err := jobDir(id)
	if err != nil {
		return Job{}, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "ack.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return Job{}, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return Job{}, err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	j, err := readJob(id)
	if err != nil {
		return Job{}, err
	}
	j = current(j)
	if j.Status != "halted" {
		return j, fmt.Errorf("job is %s, not halted", j.Status)
	}
	if j.AcknowledgedAt == nil {
		now := time.Now().UTC()
		j.AcknowledgedAt = &now
		if err := writeJob(j); err != nil {
			return Job{}, err
		}
	}
	return j, nil
}

func startRole(agent, role string) string {
	if role != "" {
		return role
	}
	if agent == "claude" || agent == "carl" || agent == "ollama" {
		return "epm"
	}
	return "coder"
}

func start(args []string) error {
	return startJob(args, "")
}

func startJob(args []string, reservedID string) error {
	invoker, invokingRole, _ := callerJob()
	if err := refuseWorkerLaunch(false); err != nil && invokingRole != "crewmate" {
		return err
	}
	f := flag.NewFlagSet("start", flag.ContinueOnError)
	cwd := f.String("cwd", "", "Git worktree or project directory")
	name := f.String("name", "", "Short job label")
	write := f.Bool("write", false, "Allow workspace-write sandbox")
	agent := f.String("agent", "codex", "Agent: codex, claude, or carl (ollama is a legacy alias)")
	role := f.String("role", "", "Role: coder or epm (default: epm with --agent claude, coder with --agent codex)")
	profileName := f.String("profile", "", "Named job profile")
	modelName := f.String("model", "", "Ollama model override")
	promptFile := f.String("prompt-file", "", "Prompt file; default: stdin")
	spawnedBy := f.String("spawned-by", "", "Agent ID from snapshot; default: detect invoking agent")
	parentJob := f.String("parent-job", "", "Requesting bridge job ID")
	fallbackFor := f.String("fallback-for", "", "Usage-halted Codex coder job ID this Claude coder replaces (required for --agent claude --role coder)")
	var contextPaths contextFlags
	f.Var(&contextPaths, "context", "Context file or directory relative to AGENT_BRIDGE_CONTEXT_DIR (repeatable, comma-separated)")
	contextWork := f.Bool("context-work", false, "Allow work-sensitive context selected by --context")
	if err := f.Parse(args); err != nil {
		return err
	}
	if invoking := ancestorJob(os.Getppid()); invoking != nil {
		if err := relayCheckDelegation(*invoking); err != nil {
			return err
		}
	}
	*agent = canonicalAgent(*agent)
	*role = startRole(*agent, *role)
	if invokingRole == "crewmate" && (*role != "coder" || *parentJob != invoker || reservedID != "") {
		return errors.New("Crewmate may only start its own coder job")
	}
	if *role == "crewmate" {
		return errors.New("only a running Captain can start a Crewmate EPM; use agent-bridge captain")
	}
	if err := validAgentRoleFB(*agent, *role, *fallbackFor); err != nil {
		return err
	}
	if *fallbackFor != "" {
		if *agent != "claude" || *role != "coder" {
			return errors.New("--fallback-for is only for --agent claude --role coder")
		}
		s, err := fallbackSnapshot()
		if err != nil {
			return err
		}
		if err := checkFallback(*fallbackFor, s); err != nil {
			return err
		}
		if *cwd == "" {
			orig, _ := readJob(*fallbackFor)
			*cwd = orig.Cwd
		}
	}
	if *cwd == "" {
		return errors.New("--cwd is required")
	}
	if f.NArg() != 0 {
		return errors.New("pass prompt on stdin or with --prompt-file")
	}
	abs, err := filepath.Abs(*cwd)
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("--cwd must be a directory")
	}
	var prompt []byte
	if *promptFile != "" {
		prompt, err = os.ReadFile(*promptFile)
	} else {
		prompt, err = io.ReadAll(io.LimitReader(os.Stdin, 1<<20+1))
	}
	if err != nil {
		return err
	}
	if len(prompt) == 0 || len(prompt) > 1<<20 {
		return errors.New("prompt must be 1 byte to 1 MiB")
	}
	profiles, err := loadProfiles()
	if err != nil {
		return err
	}
	selection := ProfileSelection{Source: "explicit", Reason: "--profile supplied"}
	if *profileName == "" {
		*profileName, selection = autoProfile(*agent, *role, prompt, abs, profiles)
	}
	profile, ok := profiles[*profileName]
	if !ok {
		return fmt.Errorf("unknown profile %q", *profileName)
	}
	if profile.Tools == "read" && (*write || *role != "coder" || reservedID != "") {
		return errors.New("read tools require a read-only coder job")
	}
	if canonicalAgent(profile.Agent) != *agent {
		return errors.New("profile agent does not match --agent")
	}
	if *modelName != "" {
		if *agent != "carl" || strings.ContainsAny(*modelName, " \t\n") {
			return errors.New("--model requires a valid Ollama model name")
		}
		profile.Model = *modelName
	}
	if *role == "epm" && *agent != "carl" && *profileName != "claude-epm" && *profileName != "claude-deep" {
		return errors.New("EPM needs an EPM-capable profile")
	}
	if *role == "coder" && (*profileName == "claude-epm" || *profileName == "ollama-epm") {
		return errors.New("EPM profile is for EPM jobs")
	}
	if (*agent == "claude" || *agent == "carl") && *role == "epm" && *write {
		if err := validateDocOwns(string(prompt)); err != nil {
			return err
		}
	}
	if *agent == "claude" && *role == "coder" {
		prompt = append([]byte(claudeCoderToolRules), prompt...)
	}
	selected, err := selectContext(contextPaths, *contextWork)
	if err != nil {
		return err
	}
	var spawner *Spawner
	if *parentJob != "" {
		parent, e := readJob(*parentJob)
		if e != nil || parent.Status != "running" || (parent.Agent != "claude" && parent.Agent != "carl" && parent.Agent != "ollama") || (parent.Role != "epm" && parent.Role != "crewmate") || !alive(parent.WorkerPID, parent.WorkerStart) {
			return errors.New("parent job is not a running EPM")
		}
		if err := relayCheckDelegation(parent); err != nil {
			return err
		}
		if parent.Depth >= maxJobDepth {
			return fmt.Errorf("nesting depth exceeds %d", maxJobDepth)
		}
		spawner = &Spawner{AgentID: parent.ID, Provider: parent.Agent, SessionID: parent.SessionID}
	} else if reservedID == "" {
		spawner, err = resolveSpawner(*spawnedBy)
		if err != nil {
			return err
		}
	}
	r, err := root()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(r, "jobs"), 0700); err != nil {
		return err
	}
	id := fmt.Sprintf("%s-%d", time.Now().UTC().Format("20060102T150405"), os.Getpid())
	if reservedID != "" {
		id = reservedID
	}
	dir, err := jobDir(id)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil && !(reservedID != "" && os.IsExist(err)) {
		return err
	}
	contextFiles, err := copyContext(dir, selected)
	if err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	if len(contextFiles) != 0 {
		prompt = contextPrompt(prompt, dir, contextFiles)
	}
	if profile.Tools == "read" {
		if len(prompt) > 2048 {
			return errors.New("ollama-phone prompt exceeds 2048 bytes; put detail in a file under --cwd")
		}
	} else if *agent != "carl" && reservedID == "" {
		prompt = append([]byte(workerRoleBlock(id, *role)), prompt...)
	}
	if err := os.WriteFile(filepath.Join(dir, "prompt.txt"), prompt, 0600); err != nil {
		return err
	}
	sandbox := "read-only"
	if *write {
		sandbox = "workspace-write"
	}
	launcher := "systemd"
	if os.Getenv("AGENT_BRIDGE_LAUNCH_MODE") == "direct" {
		launcher = "direct"
	}
	if os.Getenv("AGENT_BRIDGE_LAUNCHER") == "launcher" {
		launcher = "launcher"
	}
	depth := 0
	if spawner != nil {
		depth = 1
	}
	if *parentJob != "" {
		parent, _ := readJob(*parentJob)
		depth = parent.Depth + 1
	}
	j := Job{ID: id, Name: *name, Agent: *agent, Role: *role, Profile: profile.Name, ProfileSelection: &selection, Model: profile.Model, Effort: profile.Effort, TimeLimit: profile.TimeLimit.String(), NumCtx: profile.NumCtx, NumThread: profile.NumThread, NumPredict: profile.NumPredict, Think: profile.Think, KeepAlive: profile.KeepAlive.String(), MaxRounds: profile.MaxRounds, Tools: profile.Tools, Depth: depth, SpawnedBy: spawner, FallbackFor: *fallbackFor, Cwd: abs, Sandbox: sandbox, Launcher: launcher, Status: "queued", CreatedAt: time.Now().UTC(), EventsPath: filepath.Join(dir, "events.jsonl"), StderrPath: filepath.Join(dir, "stderr.log"), ResultPath: filepath.Join(dir, "result.txt"), ContextFiles: contextFiles}
	if reservedID != "" {
		j.PhoneLaunchSHA256 = fmt.Sprintf("%x", sha256.Sum256(prompt))
		j.PhoneProfile, _ = parsePhoneProfile(prompt)
	}
	if err := writeJob(j); err != nil {
		return err
	}
	if reservedID != "" {
		if err := syncPhoneJob(dir); err != nil {
			return err
		}
		return dispatchPhoneWorker(j)
	}
	self, err := os.Executable()
	if err != nil {
		return finishError(&j, err)
	}
	if os.Getenv("AGENT_BRIDGE_LAUNCH_MODE") != "direct" {
		if *agent == "carl" {
			cmd := exec.Command("systemd-run", "--user", "--quiet", "--collect", "--service-type=exec", "--unit=agent-bridge-"+id, "--setenv=AGENT_BRIDGE_STATE_DIR="+r, self, "_worker", id)
			if out, err := cmd.CombinedOutput(); err != nil {
				j.Status, j.Error = "failed", strings.TrimSpace(string(out))
				_ = writeJob(j)
				return fmt.Errorf("systemd-run: %w: %s", err, strings.TrimSpace(string(out)))
			}
			fmt.Println(id)
			return nil
		}
		binEnv, defaultBin := "AGENT_BRIDGE_CODEX_BIN", "codex"
		if *agent == "claude" {
			binEnv, defaultBin = "AGENT_BRIDGE_CLAUDE_BIN", "claude"
		}
		bin := os.Getenv(binEnv)
		if bin == "" {
			bin = defaultBin
		}
		if bin, err = exec.LookPath(bin); err != nil {
			return finishError(&j, err)
		}
		cmd := exec.Command("systemd-run", "--user", "--quiet", "--collect", "--service-type=exec", "--unit=agent-bridge-"+id,
			"--setenv=AGENT_BRIDGE_STATE_DIR="+r, "--setenv="+binEnv+"="+bin, self, "_worker", id)
		if out, err := cmd.CombinedOutput(); err != nil {
			j.Status, j.Error = "failed", strings.TrimSpace(string(out))
			_ = writeJob(j)
			return fmt.Errorf("systemd-run: %w: %s", err, strings.TrimSpace(string(out)))
		}
		fmt.Println(id)
		return nil
	}
	cmd := exec.Command(self, "_worker", id)
	cmd.Env = bridgeChildEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		j.Status, j.Error = "failed", err.Error()
		_ = writeJob(j)
		return err
	}
	fmt.Println(id)
	return cmd.Process.Release()
}

func worker(id string) error {
	if strings.HasPrefix(id, phoneJobPrefix) || strings.HasPrefix(id, phoneCoderChildPrefix) {
		return withPhoneWorker(id, runWorker)
	}
	return runWorker(id)
}
func runWorker(id string) error {
	syscall.Umask(0077)
	j, err := readJob(id)
	if err != nil {
		return err
	}
	dir, _ := jobDir(id)
	j.WorkerPID = os.Getpid()
	j.WorkerStart = processStart(j.WorkerPID)
	j.Status = "starting"
	if err := writeJob(j); err != nil {
		return err
	}
	if strings.HasPrefix(id, phoneJobPrefix) {
		if err := syncPhoneJob(dir); err != nil {
			return err
		}
	}
	defer os.Remove(filepath.Join(dir, "prompt.txt"))
	stdin, err := os.Open(filepath.Join(dir, "prompt.txt"))
	if err != nil {
		return finishError(&j, err)
	}
	defer stdin.Close()
	phoneChild := strings.HasPrefix(j.ID, phoneCoderChildPrefix)
	if phoneChild {
		prompt, readErr := io.ReadAll(io.LimitReader(stdin, 1<<20+1))
		if readErr != nil || len(prompt) > 1<<20 || fmt.Sprintf("%x", sha256.Sum256(prompt)) != j.PhoneLaunchSHA256 ||
			j.SpawnedBy == nil || j.SpawnedBy.AgentID != phoneJobPrefix+strings.TrimPrefix(j.ID, phoneCoderChildPrefix) {
			return finishError(&j, errors.New("signed phone child prompt or parent mismatch"))
		}
		if _, err := stdin.Seek(0, io.SeekStart); err != nil {
			return finishError(&j, err)
		}
	}
	events, err := os.OpenFile(j.EventsPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return finishError(&j, err)
	}
	defer events.Close()
	stderr, err := os.OpenFile(j.StderrPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return finishError(&j, err)
	}
	defer stderr.Close()
	if (j.Agent == "claude" || j.Agent == "carl" || j.Agent == "ollama") && j.Role == "epm" {
		if err := snapshotClaudeWorktree(j); err != nil {
			return finishError(&j, err)
		}
	}
	if j.Agent == "carl" || j.Agent == "ollama" {
		prompt, err := io.ReadAll(io.LimitReader(stdin, 1<<20+1))
		if err != nil {
			return finishError(&j, err)
		}
		if strings.HasPrefix(j.ID, phoneJobPrefix) && fmt.Sprintf("%x", sha256.Sum256(prompt)) != j.PhoneLaunchSHA256 {
			return finishError(&j, errors.New("signed phone prompt digest mismatch"))
		}
		profile, parseErr := parsePhoneProfile(prompt)
		if strings.HasPrefix(j.ID, phoneJobPrefix) && parseErr != nil {
			return finishError(&j, parseErr)
		}
		if strings.HasPrefix(j.ID, phoneJobPrefix) && (profile == phoneRelayReaderProfile || profile == phoneCoderProfile) {
			err = runConfinedPhoneJob(&j, profile, events)
		} else {
			err = runOllamaJob(&j, prompt, events, stderr)
		}
		if strings.HasPrefix(j.ID, phoneJobPrefix) && err != nil && (j.Status == "running" || j.Status == "starting") {
			return finishError(&j, err)
		}
		if j.Role == "epm" {
			if auditErr := auditClaudeJob(&j); auditErr != nil {
				j.Status = "failed"
				j.Error = auditErr.Error()
				_ = writeJob(j)
				return auditErr
			}
			_ = writeJob(j)
		}
		return err
	}
	var cmd *exec.Cmd
	if j.Agent == "claude" {
		bin := os.Getenv("AGENT_BRIDGE_CLAUDE_BIN")
		if bin == "" {
			bin = "claude"
		}
		tools, availableTools := claudeTools(j)
		args := []string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "dontAsk", "--tools=" + availableTools, "--allowed-tools=" + tools}
		if j.Role == "epm" {
			args = append(args, "--restricted")
		}
		if j.Model != "" {
			args = append(args, "--model", j.Model, "--effort", j.Effort)
		}
		cmd = exec.Command(bin, args...)
		cmd.Dir = j.Cwd
	} else {
		bin := os.Getenv("AGENT_BRIDGE_CODEX_BIN")
		if bin == "" {
			bin = "codex"
		}
		if strings.HasPrefix(j.ID, phoneCoderChildPrefix) {
			cmd, err = phoneCodexCommand(j, bin)
			if err != nil {
				return finishError(&j, err)
			}
		} else {
			args := []string{"exec", "--json", "--sandbox", j.Sandbox, "--cd", j.Cwd, "--output-last-message", j.ResultPath}
			if j.NetworkDisabled {
				args = append(args, "-c", "sandbox_workspace_write.network_access=false")
			}
			if j.Model != "" {
				args = append(args, "-m", j.Model, "-c", "model_reasoning_effort="+j.Effort)
			}
			cmd = exec.Command(bin, append(args, "-")...)
		}
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, events, stderr
	cmd.Env = jobEnvFor(j, cmd.Env)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if phoneChild {
		if err := sendPhoneChildStage(j, "coder_started"); err != nil {
			return finishError(&j, err)
		}
		// Linux ties Pdeathsig to the creating thread.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
	}
	if err := cmd.Start(); err != nil {
		return finishError(&j, err)
	}
	j.CodexPID = cmd.Process.Pid
	j.CodexStart = processStart(j.CodexPID)
	j.Status = "running"
	if err := writeJob(j); err != nil {
		syscall.Kill(-j.CodexPID, syscall.SIGTERM)
		return err
	}
	if phoneChild {
		if e := sendPhoneChildStage(j, "running"); e != nil {
			_ = syscall.Kill(-j.CodexPID, syscall.SIGKILL)
			_ = cmd.Wait()
			return finishError(&j, e)
		}
	}
	limit, _ := time.ParseDuration(j.TimeLimit)
	var timedOut bool
	if limit > 0 {
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err = <-done:
		case <-time.After(limit):
			timedOut = true
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			select {
			case err = <-done:
			case <-time.After(3 * time.Second):
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				err = <-done
			}
		}
	} else {
		err = cmd.Wait()
	}
	if phoneChild && err == nil {
		if e := extractPhoneCoderResult(j); e != nil {
			return finishError(&j, e)
		}
	}
	if j.Agent == "claude" {
		if e := extractClaudeResult(j.EventsPath, j.ResultPath); e != nil && err == nil {
			err = e
		}
	}
	code := 0
	if err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) {
			code = e.ExitCode()
		} else {
			return finishError(&j, err)
		}
	}
	j.ExitCode = &code
	if timedOut {
		j.Status = "halted"
		j.Halt = &Halt{Kind: "time_limit", Code: "time_limit", Source: "launcher", DetectedAt: time.Now().UTC()}
	} else if _, err := os.Stat(filepath.Join(dir, "stop")); err == nil {
		j.Status = "stopped"
	} else if j.Halt = detectJobHalt(j.EventsPath, j.StderrPath, time.Now().UTC(), code); j.Halt != nil {
		j.Status = "halted"
	} else if code == 0 {
		j.Status = "completed"
	} else {
		j.Status = "failed"
	}
	if j.Agent == "claude" {
		if err := auditClaudeJob(&j); err != nil {
			if j.Status != "violation" {
				j.Status = "failed"
			}
			j.Error = "worktree audit: " + err.Error()
		}
	}
	return writeJob(j)
}

func finishError(j *Job, err error) error {
	j.Status, j.Error = "failed", err.Error()
	if saveErr := writeJob(*j); saveErr != nil {
		return errors.Join(err, fmt.Errorf("record job failure: %w", saveErr))
	}
	return err
}

const claudeCoderToolRules = `Tool rules:
- Use one command per Bash call. Do not use semicolons, &&, or pipes.
- Bash is limited to: go test, go vet, make ci, gofmt, git status, git diff, git log, and git add.
- Use Read, Grep, or Glob instead of cat, grep, or find in Bash.

`

const claudeCoderBash = "Bash(go test *),Bash(go vet *),Bash(make ci),Bash(gofmt *),Bash(git status *),Bash(git diff *),Bash(git log *),Bash(git add *)"

var documentPatterns = []string{"docs/**", "**/*.md", "*.md", "README*", "HANDOFF*", "task*.yaml", "report*.yaml", "task*.txt", "report*.txt"}

func claudeTools(j Job) (allowed, available string) {
	if j.Sandbox != "workspace-write" {
		return "Read,Grep,Glob", "Read,Grep,Glob"
	}
	if j.Role == "epm" {
		allowed := []string{"Read", "Grep", "Glob"}
		for _, pattern := range documentPatterns {
			allowed = append(allowed, "Edit("+pattern+")")
		}
		return strings.Join(allowed, ","), "Read,Grep,Glob,Edit,Write"
	}
	return "Read,Grep,Glob,Edit,Write," + claudeCoderBash, "Read,Grep,Glob,Edit,Write,Bash"
}

func documentPath(path string) bool {
	path = filepath.ToSlash(filepath.Clean(path))
	if path == "." || path == ".." || strings.HasPrefix(path, "../") || filepath.IsAbs(path) {
		return false
	}
	if strings.HasPrefix(path, "docs/") {
		return true
	}
	base := filepath.Base(path)
	if strings.HasSuffix(base, ".md") || strings.HasPrefix(base, "README") || strings.HasPrefix(base, "HANDOFF") {
		return true
	}
	for _, prefix := range []string{"task", "report"} {
		if strings.HasPrefix(base, prefix) && (strings.HasSuffix(base, ".yaml") || strings.HasSuffix(base, ".txt")) {
			return true
		}
	}
	return false
}

func validateDocOwns(prompt string) error {
	// Task envelopes use `owns: [path, ...]` or an indented YAML list.
	lines := strings.Split(prompt, "\n")
	inOwns := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "owns:") {
			inOwns = true
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "owns:"))
		} else if inOwns && !strings.HasPrefix(trimmed, "-") {
			inOwns = false
			continue
		} else if !inOwns {
			continue
		}
		trimmed = strings.Trim(trimmed, "[]")
		for _, item := range strings.Split(trimmed, ",") {
			path := strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(item), "-")), "'\"` ")
			if path != "" && !documentPath(path) {
				return fmt.Errorf("EPM owns non-document path %q", path)
			}
		}
	}
	return nil
}

type dirtyPath struct {
	Status string `json:"status"`
	Hash   string `json:"hash"`
}

func claudeDirtyPaths(cwd string) (map[string]dirtyPath, error) {
	cmd := exec.Command("git", "status", "--porcelain=v1", "-z", "--untracked-files=all")
	cmd.Dir = cwd
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 128 && strings.Contains(string(exit.Stderr), "not a git repository") {
			return nil, nil
		}
		return nil, err
	}
	paths := make(map[string]dirtyPath)
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 4 {
			continue
		}
		status := entry[:2]
		for _, path := range []string{entry[3:]} {
			fingerprint, err := dirtyPathFingerprint(filepath.Join(cwd, path))
			if err != nil {
				return nil, err
			}
			paths[path] = dirtyPath{Status: status, Hash: fingerprint}
		}
		if entry[0] == 'R' || entry[0] == 'C' || entry[1] == 'R' || entry[1] == 'C' {
			i++
			if i < len(fields) {
				fingerprint, err := dirtyPathFingerprint(filepath.Join(cwd, fields[i]))
				if err != nil {
					return nil, err
				}
				paths[fields[i]] = dirtyPath{Status: status, Hash: fingerprint}
			}
		}
	}
	return paths, nil
}

func dirtyPathFingerprint(path string) (string, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "deleted", nil
	}
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("symlink:%x", sha256.Sum256([]byte(target))), nil
	}
	if !info.Mode().IsRegular() {
		return info.Mode().String(), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func snapshotClaudeWorktree(j Job) error {
	paths, err := claudeDirtyPaths(j.Cwd)
	if err != nil {
		return err
	}
	dir, err := jobDir(j.ID)
	if err != nil {
		return err
	}
	b, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "worktree-baseline.json"), b, 0600)
}

func auditClaudeJob(j *Job) error {
	if j.Role != "epm" {
		return nil
	}
	paths, err := claudeDirtyPaths(j.Cwd)
	if err != nil {
		return err
	}
	baseline := make(map[string]dirtyPath)
	if dir, err := jobDir(j.ID); err == nil {
		if b, err := os.ReadFile(filepath.Join(dir, "worktree-baseline.json")); err == nil {
			if err := json.Unmarshal(b, &baseline); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	} else {
		return err
	}
	for path, state := range paths {
		if !documentPath(path) && baseline[path] != state {
			j.Violations = append(j.Violations, path)
		}
	}
	if len(j.Violations) == 0 {
		return nil
	}
	sort.Strings(j.Violations)
	j.Status = "violation"
	return appendViolationDecision(*j)
}

func appendViolationDecision(j Job) error {
	dir, err := launcherStateDir()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "decisions.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(map[string]any{"ts": time.Now().UTC(), "id": j.ID, "rule": "claude_epm_document_scope", "outcome": "violation", "violations": j.Violations})
}

func processStart(pid int) string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ""
	}
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 {
		return ""
	}
	fields := strings.Fields(string(b[end+1:]))
	if len(fields) < 20 {
		return ""
	}
	return fields[19]
}

func processParent(pid int) int {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 {
		return 0
	}
	fields := strings.Fields(string(b[end+1:]))
	if len(fields) < 2 {
		return 0
	}
	parent, _ := strconv.Atoi(fields[1])
	return parent
}

func resolveSpawner(explicit string) (*Spawner, error) {
	s, err := collectSnapshot()
	if err != nil {
		return nil, err
	}
	if explicit != "" {
		for _, a := range s.Agents {
			if a.ID == explicit {
				return &Spawner{AgentID: a.ID, Provider: a.Provider, SessionID: a.SessionID}, nil
			}
		}
		return nil, fmt.Errorf("spawning agent %q is not active in snapshot", explicit)
	}
	byPID := make(map[int]AgentUsage, len(s.Agents))
	for _, a := range s.Agents {
		if a.HostPID > 0 {
			byPID[a.HostPID] = a
		}
	}
	for pid, depth := os.Getppid(), 0; pid > 1 && depth < 32; pid, depth = processParent(pid), depth+1 {
		if a, ok := byPID[pid]; ok {
			return &Spawner{AgentID: a.ID, Provider: a.Provider, SessionID: a.SessionID}, nil
		}
	}
	return nil, nil
}

func alive(pid int, start string) bool {
	return pid > 0 && start != "" && processStart(pid) == start
}

func current(j Job) Job {
	if (j.Status == "queued" || j.Status == "starting" || j.Status == "running") && j.WorkerPID != 0 && !alive(j.WorkerPID, j.WorkerStart) && time.Since(j.UpdatedAt) > 5*time.Second {
		j.Status = "lost"
	}
	_ = scanJSONLines(j.EventsPath, func(line []byte) {
		var event struct {
			Type      string `json:"type"`
			ThreadID  string `json:"thread_id"`
			SessionID string `json:"session_id"`
			Usage     struct {
				Input           int64 `json:"input_tokens"`
				Cached          int64 `json:"cached_input_tokens"`
				CacheReadClaude int64 `json:"cache_read_input_tokens"`
				CacheWrite      int64 `json:"cache_write_input_tokens"`
				Output          int64 `json:"output_tokens"`
				Reasoning       int64 `json:"reasoning_output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(line, &event) != nil {
			return
		}
		if event.Type == "thread.started" {
			j.SessionID = event.ThreadID
			return
		}
		if event.Type == "result" && j.Agent == "claude" {
			j.SessionID = event.SessionID
			j.Usage = &TokenUsage{Input: event.Usage.Input, CacheRead: event.Usage.CacheReadClaude, CacheWrite: event.Usage.CacheWrite, Output: event.Usage.Output}
			return
		}
		if event.Type != "turn.completed" {
			return
		}
		j.Usage = &TokenUsage{Input: event.Usage.Input, CacheRead: event.Usage.Cached, CacheWrite: event.Usage.CacheWrite, Output: event.Usage.Output, Reasoning: event.Usage.Reasoning}
	})
	if j.Status == "failed" && j.Halt == nil && j.Provider == "" {
		code := 1
		if j.ExitCode != nil {
			code = *j.ExitCode
		}
		j.Halt = detectJobHalt(j.EventsPath, j.StderrPath, j.UpdatedAt, code)
		if j.Halt != nil {
			j.Status = "halted"
		}
	}
	return j
}

func list(args []string) error {
	if len(args) != 0 {
		return errors.New("list takes no arguments")
	}
	r, err := root()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Join(r, "jobs"))
	if os.IsNotExist(err) {
		fmt.Println("[]")
		return nil
	}
	if err != nil {
		return err
	}
	jobs := make([]Job, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			if j, err := readJob(e.Name()); err == nil {
				jobs = append(jobs, current(j))
			}
		}
	}
	sort.Slice(jobs, func(i, k int) bool { return jobs[i].CreatedAt.After(jobs[k].CreatedAt) })
	return json.NewEncoder(os.Stdout).Encode(jobs)
}

func show(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: agent-bridge show ID")
	}
	j, err := readJob(args[0])
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(current(j))
}

func wait(args []string) error {
	f := flag.NewFlagSet("wait", flag.ContinueOnError)
	interval := f.Duration("interval", 2*time.Second, "Status polling interval (at least 100ms)")
	if err := f.Parse(args); err != nil {
		return err
	}
	ids := f.Args()
	if len(ids) == 0 || *interval < 100*time.Millisecond {
		return errors.New("usage: agent-bridge wait [--interval 2s] ID [ID ...]")
	}
	for _, id := range ids {
		if _, err := readJob(id); err != nil {
			return err
		}
	}
	for {
		jobs := make([]Job, 0, len(ids))
		allDone := true
		for _, id := range ids {
			j, err := readJob(id)
			if err != nil {
				return err
			}
			j = current(j)
			jobs = append(jobs, j)
			if j.Status == "queued" || j.Status == "starting" || j.Status == "running" {
				allDone = false
			}
		}
		if allDone {
			if err := json.NewEncoder(os.Stdout).Encode(jobs); err != nil {
				return err
			}
			for _, j := range jobs {
				if j.Status != "completed" {
					if j.Halt != nil {
						return fmt.Errorf("job %s halted: %s (%s)", j.ID, haltLabel(j.Halt), j.Halt.Code)
					}
					return fmt.Errorf("job %s ended with status %s", j.ID, j.Status)
				}
			}
			return nil
		}
		time.Sleep(*interval)
	}
}

func ack(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: agent-bridge ack ID")
	}
	j, err := acknowledgeHalt(args[0])
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(j)
}

func stop(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: agent-bridge stop ID")
	}
	j, err := readJob(args[0])
	if err != nil {
		return err
	}
	if j.Status != "running" {
		return fmt.Errorf("job is %s", j.Status)
	}
	dir, _ := jobDir(j.ID)
	if err := os.WriteFile(filepath.Join(dir, "stop"), nil, 0600); err != nil {
		return err
	}
	if !alive(j.WorkerPID, j.WorkerStart) || canonicalAgent(j.Agent) != "carl" && !alive(j.CodexPID, j.CodexStart) {
		return errors.New("job process is no longer running")
	}
	if canonicalAgent(j.Agent) == "carl" {
		return syscall.Kill(-j.WorkerPID, syscall.SIGTERM)
	}
	return syscall.Kill(-j.CodexPID, syscall.SIGTERM)
}
