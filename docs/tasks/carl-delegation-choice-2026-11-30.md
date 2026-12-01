Role: coding worker

Goal: Align Carl's system prompt and audit labels with the owner's time-based choice between direct work and delegated coding.

Owner correction: An EPM may implement a task directly when estimated completion plus verification is faster than setting up, communicating with, waiting for, and reviewing a worker. Delegate when that total is lower or when isolation/scope makes a worker preferable. The owner explicitly revoked the absolute no-code EPM rule for this decision. Keep task documentation in the Carl project.

Owner follow-up: Carl should try to install dependencies needed for its tasks, including system-wide packages on the host. Use the existing per-command sudo handoff for privileged installs, never handle the password in model context, and verify the dependency afterward. A virtual environment is optional when useful for a specific Python project, not a default restriction or sandbox. This follow-up arrived after the worker started; coordinator may apply it in a separate reviewed change.

Evidence: session `local-harness-gpt-oss-20b-3764855-1` tried to delegate a small Snake game, met launch validation errors, then directly coded and committed. Audit marked direct `run_command` calls as `epm_violation:true`; under the owner's revised rule, that label is misleading. Do not modify the Snake repo or running session.

Own: `local_harness.go`, `local_harness_test.go`, `docs/OLLAMA-HARNESS.md`, and worktree report. Avoid VERSION, live state, Snake repo, and unrelated features. Isolated worktree. No commit.

Acceptance: Update Carl EPM system guidance to choose direct vs delegated execution using estimated total time, with checks/review and user authorization still required. Remove blanket 'delegate all code' wording and equivalent contradictions in the prompt; coder job role remains scoped. Do not add a runtime gate. Replace or clarify `epm_violation` audit semantics so permitted direct work is not labeled a violation; preserve tool arguments/outcomes and a neutral way to identify EPM direct tool use. Update tests and documentation. Keep bridge launch approval and administrative handoff unchanged.

Checks: gofmt; focused harness tests; `go test ./...`; `go vet ./...`; `git diff --check`. Report any sandbox limitations. Final detail report at `docs/tasks/carl-delegation-choice-report-2026-11-30.md` in worktree with changed files, checks/results, open items. Reply exactly report v2 YAML <=50 words, with detail absolute path.
