package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var phoneDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// phoneCodexCommand builds the dedicated Codex invocation for a signed phone
// child. The caller owns stdin, logs, result capture, process lifetime and the
// signed-prompt digest check; none of those paths become model-writable roots.
func phoneCodexCommand(j Job, providerBinary string) (*exec.Cmd, error) {
	if !strings.HasPrefix(j.ID, phoneCoderChildPrefix) || !phoneDigest.MatchString(j.PhoneLaunchSHA256) ||
		j.SpawnedBy == nil || j.SpawnedBy.AgentID != phoneJobPrefix+strings.TrimPrefix(j.ID, phoneCoderChildPrefix) {
		return nil, errors.New("phone Codex child requires a signed phone job")
	}
	if j.Agent != "codex" || j.Role != "coder" {
		return nil, errors.New("phone Codex child requires Codex coder role")
	}
	if !filepath.IsAbs(j.Cwd) || filepath.Clean(j.Cwd) != j.Cwd || filepath.Base(j.Cwd) != j.ID {
		return nil, errors.New("phone Codex workspace must be the job-named disposable repository")
	}
	resolved, err := filepath.EvalSymlinks(j.Cwd)
	if err != nil || resolved != j.Cwd {
		return nil, errors.New("phone Codex workspace must not contain symlinks")
	}
	git, err := os.Lstat(filepath.Join(j.Cwd, ".git"))
	if err != nil || !git.IsDir() {
		return nil, errors.New("phone Codex workspace requires its own .git directory")
	}
	if j.Sandbox != "workspace-write" {
		return nil, errors.New("phone Codex child requires workspace-write")
	}
	if providerBinary == "" {
		return nil, errors.New("missing Codex binary")
	}
	bin, err := exec.LookPath(providerBinary)
	if err != nil {
		return nil, err
	}
	bin, err = filepath.Abs(bin)
	if err != nil {
		return nil, err
	}

	// The profile denies host reads, reopens only Codex's minimal tool runtime,
	// and gives the single runtime workspace root write access. It deliberately
	// does not inherit :workspace, /tmp, $TMPDIR, or extra writable roots.
	profile := `permissions.phone-child={filesystem={":root"="deny",":minimal"="read",":workspace_roots"={"."="write",".git"="read",".agents"="read",".codex"="read",".aws"="read"}},network={enabled=false}}`
	args := []string{
		"exec", "--json", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--strict-config",
		"--cd", j.Cwd,
		"-c", `default_permissions="phone-child"`,
		"-c", profile,
		"-c", `approval_policy="never"`,
		"-c", `shell_environment_policy.inherit="none"`,
		"-c", `shell_environment_policy.ignore_default_excludes=false`,
		"-c", `shell_environment_policy.experimental_use_profile=false`,
		"-c", `plugins._default.enabled=false`,
		"-c", `tools.web_search=false`,
		"-c", `skills.bundled.enabled=false`,
		"-c", `skills.include_instructions=false`,
		"-c", fmt.Sprintf("projects.%q.trust_level=\"untrusted\"", j.Cwd),
		"--disable", "hooks", "--disable", "apps", "--disable", "plugins",
		"--disable", "browser_use", "--disable", "computer_use",
		"--disable", "multi_agent", "--disable", "web_search_indexed_default",
		"--disable", "search_tool", "--disable", "network_proxy",
		"--disable", "tool_suggest", "--disable", "in_app_browser",
	}
	if j.Model != "" {
		args = append(args, "--model", j.Model)
	}
	if j.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+j.Effort)
	}
	args = append(args, "-")
	cmd := exec.Command(bin, args...)
	cmd.Dir = j.Cwd
	cmd.Env = []string{}
	// Provider auth remains with the Codex process. The shell tool receives no
	// inherited variables because of shell_environment_policy.inherit=none.
	for _, key := range []string{"HOME", "CODEX_HOME", "OPENAI_API_KEY", "PATH"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	return cmd, nil
}
