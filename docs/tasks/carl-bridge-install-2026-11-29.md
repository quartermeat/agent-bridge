# Agent bridge binary for spawned Carl jobs

Role: coding worker. Fresh supervised job with its own worktree. Do not commit.

Goal: Build current `agent-bridge` source and install it in `/home/quartermeat/.local/bin/agent-bridge` so new bridge jobs use the Carl event logging added in v0.35.0. Existing Carl and bridge processes must remain running.

Own `VERSION`, `docs/tasks/carl-bridge-install-report-2026-11-29.md`, temporary build files in this worktree, the installed `/home/quartermeat/.local/bin/agent-bridge`, and one unique backup of its old binary. Avoid source code, other binaries/config, processes, and unrelated files. Prepare `VERSION` as 0.35.2 only after building from commit `5b985b0` and verifying the artifact; do not rebuild after the version edit.

Build from this exact worktree commit with the documented Go toolchain. Use an executable named `agent-bridge`; command dispatch depends on argv[0]. Verify the built command can run `snapshot` under the user's environment. Record before/after SHA-256 and file ownership/mode. Back up the old installed binary without overwriting prior backups, then install the new one by copying to a unique temp file in the same directory and atomic rename. Preserve owner `quartermeat:quartermeat`, executable mode, and any running process. Do not restart services or model sessions. Verify the installed binary's hash matches the built artifact and `agent-bridge snapshot` works as `quartermeat`. Report the exact commands/results and limits. If blocked, preserve old binary and report partial.

Final message is exactly report v2 YAML, 50 words or fewer, no code fence or prose. Write details to `/home/quartermeat/worktrees/agent-bridge-carl-bridge-install/docs/tasks/carl-bridge-install-report-2026-11-29.md`.
