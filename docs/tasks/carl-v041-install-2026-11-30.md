# Install Carl v0.41.0 user binaries

Role: coding worker. Fresh supervised job in an isolated worktree. Do not commit, restart services, terminate processes, invoke sudo, or read the private handoff archive.

Build reviewed commit `55f6e7f` as executable files named `carl` and `agent-bridge`. Own `VERSION`, `docs/tasks/carl-v041-install-report-2026-11-30.md`, temporary build artifacts in this worktree, `/home/quartermeat/.local/bin/carl`, `/home/quartermeat/.local/bin/agent-bridge`, and unique backups of the old installed binaries. Avoid all source edits and other paths. Prepare `VERSION` as 0.41.1 only after building, for the later documentation commit.

Verify source commit, build hashes, executable modes, and command dispatch (`carl perf --n 1`, `agent-bridge snapshot`) as `quartermeat`. Record current installed hashes, owners, modes, and Carl/bridge PIDs. Back up each old binary with exclusive creation and matching hash. Stage new copies within the destination directory, set owner `quartermeat:quartermeat` and executable mode, verify staged hash, then atomically rename and fsync. On failure preserve or restore old binaries. Verify installed hashes, owners, modes, smoke commands, and PIDs after installation. Already-running processes keep their old code; do not claim they gained context loading. Report exact commands/results and open items.

Final message exactly report v2 YAML, 50 words or fewer, no fence or prose. Detail path: `/home/quartermeat/worktrees/agent-bridge-carl-v041-install/docs/tasks/carl-v041-install-report-2026-11-30.md`.
