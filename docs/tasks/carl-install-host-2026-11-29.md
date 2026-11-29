# Carl binary installation, host worker

Role: coding worker. Fresh supervised job after bridge job `20261129T210326-2433334` could not write the destination due to its sandbox. Work only in this worktree and the explicitly owned installed binary paths. Do not commit.

Goal: Install reviewed Carl v0.35.0 from `/home/quartermeat/worktrees/agent-bridge-carl-install/carl` to `/home/quartermeat/.local/bin/carl`, preserving the old binary and any running processes.

Owned paths: `/home/quartermeat/.local/bin/carl`, a new uniquely named backup of the old binary in the same directory, a temporary destination file for atomic rename, and `docs/tasks/carl-install-host-report-2026-11-29.md` in this worktree. Do not edit source code, version, config, other binaries, or any other file.

Before copying, verify the source is an executable and has SHA-256 `42c6804cf19a815030ee17ef51cbc42c3e0722126307808c55fcdfec9b488822`; verify worktree source commit `765d94adeec3cd2f676decf2708027b103fa470c`. Record currently running Carl PID(s). Make a non-overwriting backup of the installed binary; build no new code. Copy source to a unique temp file under the destination directory, set executable permissions, then atomically rename over `carl`. If any step fails, preserve the existing binary. Verify the installed SHA-256 and `/home/quartermeat/.local/bin/carl perf --n 1` valid JSON. Check any prior running Carl process was not stopped. Do not launch a model turn or restart a process. Report exact commands/results.

Final message must be exactly this YAML, 50 words or fewer, no code fence or prose:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /home/quartermeat/worktrees/agent-bridge-carl-install-host/docs/tasks/carl-install-host-report-2026-11-29.md
```
