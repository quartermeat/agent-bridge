Role: coding worker.

Goal: install the reviewed v0.44.0 Carl and agent-bridge binaries for future launches, without restarting running Carl or services.

Source: `/home/quartermeat/work/agent-bridge` at commit `836f1ec`, tag `v0.44.0`. Use your isolated worktree to build exact `carl` and `agent-bridge` entry points according to repository build instructions. Check source commit before building. Owned host paths: `/home/quartermeat/.local/bin/carl`, `/home/quartermeat/.local/bin/agent-bridge`; create timestamped private backups of existing files before replacement. Preserve executable mode and `quartermeat` ownership. Avoid all other binaries, settings, services, and running processes. Do not commit.

Acceptance: both installed binaries are built from v0.44.0, `carl perf --n 1` works, `agent-bridge --help` or a safe read-only equivalent works, hashes and owners/modes are reported, and restoration commands are documented. Write report to `docs/tasks/carl-v044-install-report-2026-11-30.md` in your worktree.

Checks: compare source commit and tag; `go test ./...` is already passed in integration and need not be rerun; `sha256sum` installed and built binaries; `stat` owners/modes; `carl perf --n 1`; `agent-bridge version` or safe read-only equivalent.

Report format (final message, 50 words or fewer, no prose around it):

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
