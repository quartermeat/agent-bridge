# Carl EPM tool list and report repair

Role: coding worker. Work in this isolated worktree; do not commit, install binaries, restart Carl, or change unrelated files.

## Evidence and goal

Live Carl EPM job `20261130T220045-3028089` attempted `run_command` despite task v1 `avoid: [commands]`. The runtime gate blocked it, but the model spent a request on it. Its final answer was prose; the bridge correctly marked the job failed. See `/home/quartermeat/work/agent-bridge/docs/tasks/carl-smoke2-review-2026-11-30.md`. Improve the model-facing tool set and give one bounded chance to repair report formatting, while keeping task-gate failures visible.

## Scope

Own `local_harness.go`, `local_harness_test.go`, `README.md`, `docs/OLLAMA-HARNESS.md`, `VERSION`, and `docs/tasks/carl-report-repair-report-2026-11-30.md`. Avoid all other files. Prepare `VERSION` as 0.43.0 for a new feature, unless main advances; report any conflict. Interactive Carl and non-task jobs must remain compatible.

## Requirements

For a Carl EPM task v1 job whose `avoid` explicitly contains `commands` or `run_command`, omit `run_command` from each Ollama request's `tools` schema. Keep the existing runtime rejection as defense if the model still emits a call. Do not filter based on arbitrary prose. Preserve other tools and coder/interactive behavior.

For a task v1 job with an invalid final report v2, make at most one extra model request with no tools and an explicit fixed formatting reminder. It must not execute or offer new tools, write files, or repeat the task. If the corrected answer validates, save it and complete the job; if it does not, save the raw final answer and mark the job failed with a clear reason. Emit a payload-free repair event or otherwise make the retry observable. Keep the total retry bounded and preserve earlier task/turn metrics. Do not weaken the existing report v2 validator, ownership gate, or worktree audit. A valid first answer must not incur a retry.

Focused tests with a fake Ollama server should inspect the request tool schema, verify runtime rejection remains, verify invalid-first/valid-second success with no tools in the second request, invalid-both failure and raw result preservation, valid-first no retry, and non-task compatibility. Run `gofmt -l .`, `go test ./...`, `go vet ./...`, and `git diff --check`. Record changed files/checks/open items in the report. Final response exactly report v2 YAML under 50 words, no fence/prose, with detail `/home/quartermeat/worktrees/agent-bridge-carl-report-repair/docs/tasks/carl-report-repair-report-2026-11-30.md`.
