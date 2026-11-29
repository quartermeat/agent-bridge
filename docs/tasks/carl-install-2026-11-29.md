# Carl v0.35.0 user binary installation

Role: coding worker

## Goal and ownership

Install the reviewed Carl v0.35.0 binary for future user launches without interrupting the running interactive Carl process. Own `VERSION`, `docs/tasks/carl-install-report-2026-11-29.md`, the temporary build output in this worktree, and `/home/quartermeat/.local/bin/carl` plus one private backup of the previous binary. Do not edit source code or unrelated paths. Do not commit.

## Context

The coordinator integrated and tagged v0.35.0 on `main`. Go tests, vet, and formatting passed. Carl PID 2210819 was launched from the old Nov 9 binary and should remain running. The new binary adds `carl/turns.jsonl`, `carl/events.jsonl`, and `carl perf`. The user explicitly requested logging and local Carl improvement. The bridge worker sandbox may prevent writing outside the worktree; if so, preserve the built artifact, report the exact failure, and stop. Do not bypass a self-modification safeguard.

## Procedure and checks

Build from this worktree's exact commit with the documented Go toolchain. Verify the built binary's `carl perf --n 1` output is valid JSON and has no audit payload. Compare version/commit. Back up the installed binary without overwriting an existing backup. Install via an atomic rename as the user, preserving executable permissions and avoiding any interrupted process. Verify the installed binary hash matches the built artifact and `carl perf --n 1` works. Confirm the original Carl PID still runs. Prepare `VERSION` as 0.35.1 for the documentation/integration commit; do not embed 0.35.1 in the binary build itself. Record exact commands and results in the report. If any install step fails, leave existing binary intact and report partial.

## Report spec (v2)

Final reply is exactly this YAML, 50 words or fewer, no code fence or prose:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /home/quartermeat/worktrees/agent-bridge-carl-install/docs/tasks/carl-install-report-2026-11-29.md
```

The report file lists changed files, each check/result, open items, and artifacts.
