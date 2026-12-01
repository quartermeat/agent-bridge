Role: coding worker

Goal: Activate the reviewed v0.49.0 release on this host, preserving the running interactive Carl, Ollama, and game processes.

Own: host user binaries `~/.local/bin/carl` and `~/.local/bin/agent-bridge`, their private backups, the user-scoped Carl system-check schedule/timer, and this task's report file. Avoid project code, VERSION, and unrelated schedules/services.

Use an isolated worktree at commit `b33ea38` (tag `v0.49.0`); do not commit. Read this project's AGENTS.md and docs/HANDOFF.md. Build both Go binaries from that exact revision. Back up existing binaries, install as quartermeat with executable mode, then verify SHA-256 against fresh build and owner/mode. Preserve running sessions; no process restarts.

Update the existing `carl-system-check` schedule from packaging/carl-system-check.yaml so the timer uses `AccuracySec=1s`. Use agent-bridge's approval-gated remove/add workflow and approve only the exact requests generated for this change, as the user's on-the-hour request authorizes it. Keep any gap brief. Verify unit syntax, enabled/active timer, next trigger, and `systemctl --user show` effective accuracy. Run `carl system-check` and `carl system-check --latest`; confirm logs and zero Ollama model requests. If a step fails, restore the previous binaries and schedule and report precisely.

Checks: `go test ./...`; `go vet ./...`; `sha256sum` installed versus build; `systemd-analyze --user verify` timer/service; `systemctl --user is-enabled` and `is-active` timer; `systemctl --user show ... -p AccuracyUSec -p NextElapseUSecRealtime`; `carl system-check --latest`.

Report file: `docs/tasks/carl-v049-host-report-2026-11-30.md` in your isolated worktree. Include changed host paths, commands/results, backups, schedule approval IDs, verification outputs, and open items. Final reply exactly:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
