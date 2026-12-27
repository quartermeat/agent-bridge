package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const maxJobDepth = 3

// callerJob identifies a bridge job the current process runs inside. Process
// ancestry is checked first; the environment is a second signal.
func callerJob() (id, role string, ok bool) {
	if j := ancestorJob(os.Getppid()); j != nil {
		return j.ID, j.Role, true
	}
	if id := os.Getenv("AGENT_BRIDGE_JOB_ID"); id != "" {
		role := os.Getenv("AGENT_BRIDGE_JOB_ROLE")
		if role == "" {
			role = "coder"
		}
		return id, role, true
	}
	return "", "", false
}

// refuseWorkerLaunch rejects job-launching commands from inside a bridge
// worker. Coder jobs never launch. EPM jobs may launch only when allowEPM is
// set (the documented request path).
func refuseWorkerLaunch(allowEPM bool) error {
	id, role, ok := callerJob()
	if !ok || (allowEPM && role == "epm") {
		return nil
	}
	if role == "epm" {
		return fmt.Errorf("bridge EPM jobs cannot launch jobs directly (job %s, role epm); use agent-bridge request", id)
	}
	return fmt.Errorf("bridge workers cannot launch jobs (job %s, role %s); finish the task or report partial/blocked", id, role)
}

// workerCommandAllowed is the complete command policy inside a bridge job.
// Unknown commands are refused before dispatch. Keep subcommands explicit so
// adding a mutating operation to a command does not silently make it available.
func workerCommandAllowed(role string, args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "crewmate", "captain-mcp":
		return role == "captain"
	case "crewmate-mcp", "start":
		return role == "crewmate"
	case "request":
		return role == "epm"
	case "request-status", "approvals", "list", "show", "wait", "snapshot", "latest", "watch", "voice-log":
		return true
	case "schedule":
		return len(args) > 1 && (args[1] == "list" || args[1] == "show")
	case "local-queue":
		return len(args) > 1 && (args[1] == "status" || args[1] == "report")
	case "local-model":
		// yield intentionally wraps an arbitrary command while releasing the GPU.
		return len(args) > 1 && (args[1] == "status" || args[1] == "yield")
	}
	return false
}

func refuseWorkerCommand(args []string) error {
	if len(args) == 2 && args[0] == "_worker" && strings.HasPrefix(args[1], phoneCoderChildPrefix) && directPhoneDispatch(args[1]) {
		return nil
	}
	id, role, ok := callerJob()
	if role == "crewmate" && len(args) == 2 && args[0] == "_worker" {
		j, err := readJob(args[1])
		if err == nil && j.ID == args[1] && j.Status == "queued" && j.Role == "coder" && j.Launcher == "direct" && j.SpawnedBy != nil && j.SpawnedBy.AgentID == id {
			return nil
		}
	}
	if !ok || workerCommandAllowed(role, args) {
		return nil
	}
	return refuseWorkerLaunch(false)
}

func bridgeChildEnv() []string {
	var env []string
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "AGENT_BRIDGE_LAUNCHER=") {
			env = append(env, item)
		}
	}
	return env
}

func jobEnv(j Job) []string {
	return jobEnvFor(j, nil)
}
func jobEnvFor(j Job, env []string) []string {
	if env == nil {
		env = bridgeChildEnv()
	}
	return append(env,
		"AGENT_BRIDGE_JOB_ID="+j.ID,
		"AGENT_BRIDGE_JOB_ROLE="+j.Role,
		"AGENT_BRIDGE_JOB_DEPTH="+strconv.Itoa(j.Depth),
	)
}

func workerRoleBlock(id, role string) string {
	b := fmt.Sprintf("Bridge worker role: job %s, role %s.\nThis session is a bridge worker, not the interactive EPM. This role overrides any EPM instructions in AGENTS.md or CLAUDE.md. Do the task yourself. Your final message must be one bare `report: v2` YAML document of at most 50 words: no fences or prose, with keys status, summary, checks, and an absolute detail path.\n", id, role)
	if role == "coder" {
		b += "Launch no jobs: do not run agent-bridge start, request, ask, local, or schedule.\n"
	} else {
		b += "Launch jobs only with agent-bridge request; never use start.\n"
	}
	return b + "\n"
}

// The signed phone EPM directly dispatches only its own fixed Codex child.
// The worker lock and prompt digest checks still apply at dispatch.
func directPhoneDispatch(id string) bool {
	parentID := phoneJobPrefix + strings.TrimPrefix(id, phoneCoderChildPrefix)
	parent, err := readJob(parentID)
	if err != nil || parent.ID != parentID || parent.Agent != "carl" || parent.Role != "epm" || parent.PhoneProfile != phoneCoderProfile || parent.Status != "running" || parent.WorkerPID != os.Getppid() || !alive(parent.WorkerPID, parent.WorkerStart) || parent.PhoneLaunchSHA256 == "" {
		return false
	}
	child, err := readJob(id)
	return err == nil && child.ID == id && child.Agent == "codex" && child.Role == "coder" && child.Status == "queued" && child.Launcher == "direct" && child.NetworkDisabled && child.PhoneLaunchSHA256 != "" && child.SpawnedBy != nil && child.SpawnedBy.AgentID == parentID
}
