Role: coding worker.

Goal: install reviewed v0.48.0 Carl/agent-bridge binaries and activate the owner's explicitly requested hourly Carl systems check using the existing schedule approval workflow.

Source: commit `eab74db`, annotated tag `v0.48.0`, in isolated worktree `/home/quartermeat/worktrees/agent-bridge-carl-v048-host`. Confirm both hashes before building. Owned host paths: `/home/quartermeat/.local/bin/carl`, `/home/quartermeat/.local/bin/agent-bridge`, their private timestamped backups, the Carl system-check JSONL under the existing bridge state root, and the scheduler's files for ID `carl-system-check` only. Do not edit source, other services, running Carl, Ollama, the game, or system-wide configuration. Do not commit or tag.

1. Build the root Go package from this exact tag as user `quartermeat`. Back up the two installed binaries privately, stage replacements, and atomically rename. Preserve owner/mode 755. Verify installed hashes match build outputs.
2. Run `carl system-check` and `carl system-check --latest` as `quartermeat`; record JSON status and private log owner/mode. A degraded result may be valid if a real probe is unavailable; explain it. Verify `agent-bridge list` works.
3. Validate `packaging/carl-system-check.yaml`; run `agent-bridge schedule add FILE` as `quartermeat`, inspect its pending request, then approve that exact ID. The owner has explicitly authorized the hourly check in this conversation; use the approval gate, do not bypass it. Verify generated user timer/service, `OnCalendar=hourly`, enabled/active status, and next trigger with `systemctl --user list-timers` and `systemd-analyze verify`. Do not trigger extra model inference.
4. Write report `docs/tasks/carl-v048-host-report-2026-11-30.md` in your worktree with exact commands/results, hashes, backups, schedule request ID, timer state/next trigger, rollback commands, and open items. If any check fails, preserve evidence, report partial/failed, and avoid claiming the timer is active.

Use `runuser -u quartermeat -- env PATH=/home/quartermeat/.local/bin:/usr/local/bin:/usr/bin:/bin XDG_RUNTIME_DIR=/run/user/1000 DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus ...` for user service commands when running as root. Do not expose secrets. Report final v2 YAML, <=50 words:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
