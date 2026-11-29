# Carl interactive administrator handoff

Role: coding worker. Work in this isolated worktree; do not commit, install, restart a process, or change sudo policy.

## Goal

Give interactive Carl a user-approved way to request one administrative command through the local terminal. Carl must never receive, store, transmit, or log the password or privileged command output. This implements the user's request to be prompted for root authorization while retaining native sudo policy. A webcam presence signal is a possible future addition, not an authentication substitute in this task.

## Scope

Own `local_harness.go`, `local_harness_test.go`, `README.md`, `docs/OLLAMA-HARNESS.md`, and `VERSION`. Avoid all other paths. The coordinator owns this task document. Prepare VERSION as `0.36.0`; main is at `0.35.1` now and may advance to `0.35.2` for a separate binary install before integration. Preserve all existing Carl tool, audit, event, and performance behavior.

## Requirements

Add a clearly named tool (e.g. `request_admin_command`) taking an explicit command. Only an interactive Carl with a real controlling terminal may use it. Reject bridge jobs, prompt-file/non-TTY use, empty commands, and any invocation where the terminal cannot be opened. Always present the full exact command and obtain a fresh affirmative user confirmation, even when Carl was launched with `--yes`. Do not permit a model-supplied password or use `sudo -S`, askpass, environment variables, or a custom password reader. After confirmation, hand the terminal directly to `sudo -k -- /bin/sh -c COMMAND` (or equivalent) so the native sudo prompt receives the password. `sudo -k` with a command ignores cached credentials and does not refresh them, per sudo documentation. Keep terminal input/output outside model messages, tool-result payloads, Carl's audit outcome, and lifecycle events. Return only a fixed outcome and exit status to the model. Do not capture the privileged command's stdout/stderr. Respect cancellation or an explicit timeout without leaving a detached privileged child. Avoid changing system-wide configuration.

Update the Carl system prompt and user docs to explain: current user-level host access; the new interactive admin handoff; per-action confirmation and native password entry; no elevated access in bridge jobs; a direct user request still governs which actions Carl should propose. Do not weaken EPM worker delegation for project code. Tests must use a fake sudo or injectable runner and never invoke real sudo. Cover denial, no TTY/job mode, `--yes`, exact command confirmation, exit handling, and absence of secret sentinel from all model/log paths. Include meaningful test of `sudo -k` invocation. Run `gofmt -l .`, `go test ./...`, `go vet ./...`, and `git diff --check`.

Write detailed report to `docs/tasks/carl-admin-handoff-report-2026-11-29.md` in this worktree. Final message is exactly report v2 YAML under 50 words, with no fence or prose:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /home/quartermeat/worktrees/agent-bridge-carl-admin/docs/tasks/carl-admin-handoff-report-2026-11-29.md
```
