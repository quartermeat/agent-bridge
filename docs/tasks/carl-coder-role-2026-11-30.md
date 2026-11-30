Role: coding worker.

Goal: make Carl's explicitly assigned `--role coder` bridge jobs receive coder-specific instructions and tools, avoiding wasteful EPM delegation attempts.

Evidence: Carl coder job `20261130T223229-3220369` made no edit on a one-line `VERSION` task after 32,066 input/9,836 output tokens and attempted `spawn_agent` (runtime denied). `local_harness.go` currently uses the EPM `harnessSystem` for every role and advertises `spawn_agent` to coder jobs. See `docs/tasks/carl-v0441-worker-selection-2026-11-30.md`.

Own: `local_harness.go`, `local_harness_test.go`, `README.md`, `docs/OLLAMA-HARNESS.md`, `VERSION`, and your report `docs/tasks/carl-coder-role-report-2026-11-30.md`. Avoid other source/data/config files, private context, and running jobs. Do not install binaries, restart Carl, commit, or tag.

Requirements:

1. In a bridge job explicitly assigned `Role: coder`, the first system message must say Carl is the assigned coding worker, should do its scoped task in its worktree, follow owned paths/checks, and return report v2. It must not instruct a coder to delegate code as an EPM. Interactive Carl and EPM jobs keep their existing EPM identity and behavior.
2. Omit `spawn_agent`, `list_jobs`, `wait_job`, and `read_job` from coder job Ollama tool schemas, and reject any such call at runtime before side effects. Omit `request_admin_command` from all bridge-job tool schemas while keeping the existing runtime denial. Keep interactive EPM spawn and admin handoff behavior.
3. Add focused fake Ollama and direct runtime tests proving the coder system text, tool schemas, and denials. Ensure the task v1 report gate and EPM command filtering still pass.
4. Document the role-specific behavior and limits. Prepare the next minor VERSION from the current main version, only if the base remains unchanged; otherwise report the needed version rather than guessing.

Checks: `gofmt -l .`, `go test ./...`, `go vet ./...`, `git diff --check`, `git status --short`. Use `/home/quartermeat/.local/bin/go` if `go` is not on PATH. Report each command and result, changed files, open items, and artifacts in your report file.

Final message (50 words or fewer, exact YAML):

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
