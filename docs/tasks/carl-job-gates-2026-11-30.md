# Carl EPM job scope and result gates

Role: coding worker. Work only in this isolated worktree; do not commit, install binaries, restart Carl, or alter unrelated files.

## Evidence and goal

Carl EPM smoke job `20261129T211101-2469231` completed and wrote a document, but called `run_command` despite `avoid: [commands]`; the audit marked `epm_violation: true`. Its final result was plain prose, not report v2 YAML, and its document omitted requested details. See `docs/tasks/carl-smoke-review-2026-11-29.md`. Make these failures visible and prevent the forbidden command in future `task: v1` Carl EPM jobs. Preserve interactive Carl behavior and casual jobs without a task v1 envelope.

## Ownership

Own `local_harness.go`, `local_harness_test.go`, `main.go` only if required, `README.md`, `docs/OLLAMA-HARNESS.md`, `VERSION`, and `docs/tasks/carl-job-gates-report-2026-11-30.md`. Avoid all other files. Prepare VERSION as 0.42.0 for a feature commit; main is v0.41.0 at assignment and may advance concurrently.

## Requirements

Parse only the structured task v1 envelope for these gates, using the existing `parseTaskSignals` where possible. For Carl EPM jobs, when `avoid` explicitly includes `commands` or `run_command`, reject `run_command` before execution with a clear fixed tool error and keep the attempted call in the audit. Do not infer this restriction from arbitrary prose. For document-writing EPM jobs with `owns`, refuse writes outside owned document paths, not only after the fact; preserve existing worktree audit as a second check. Avoid changing coder and interactive tools. Keep paths canonical and do not let a path spelling bypass the owns check. If pattern ownership is ambiguous, document the limit rather than silently granting broader access.

For a Carl job given a task v1 envelope, validate the final response as an unfenced report v2 YAML document with required `report`, `status`, `summary`, `checks`, and `detail` fields. Preserve the raw final result for review. Mark the bridge job failed (or a precise violation status) with a clear error when format is invalid; never mark it completed merely because the process exited. A successful `done` report's detail file must exist under the job worktree when it is a document-writing job. Do not trust a model-reported check claim without checks; the status gate is structural only. Keep non-task prompts compatible. Add focused tests for forbidden command, permitted read-only command when not avoided, in/out-of-scope document writes, malformed/fenced report, valid report, and raw result preservation. Do not run a real model in tests.

Update docs with the gate and practical limits. Run `gofmt -l .`, `go test ./...`, `go vet ./...`, and `git diff --check`. Report changed files/checks/open items in `docs/tasks/carl-job-gates-report-2026-11-30.md`.

Final reply exactly report v2 YAML, 50 words or fewer, no fence/prose, with detail `/home/quartermeat/worktrees/agent-bridge-carl-job-gates/docs/tasks/carl-job-gates-report-2026-11-30.md`.
