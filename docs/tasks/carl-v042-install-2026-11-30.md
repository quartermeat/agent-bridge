# Install Carl v0.42.0 user binaries

Role: coding worker. Fresh supervised job in its own worktree. Do not commit, restart processes, invoke sudo, or edit source.

Build exact reviewed commit `3861df5` as executables named `carl` and `agent-bridge`. Own `VERSION`, `docs/tasks/carl-v042-install-report-2026-11-30.md`, temporary artifacts in this worktree, both installed binary paths under `/home/quartermeat/.local/bin`, and unique backups. Avoid all other files. Prepare VERSION as 0.42.1 only after building from v0.42.0.

Verify source commit, hashes, owners, modes, and command dispatch (`carl perf --n 1`, `agent-bridge snapshot`) as `quartermeat`. Record current installed hashes and running Carl/bridge PIDs. Back up old binaries exclusively, stage new copies in the destination directory, set owner `quartermeat:quartermeat` and executable mode, verify stage hashes, atomically rename, and fsync. Preserve or restore old binaries on failure. Verify installed hashes, owners, modes, smoke commands, and that previously running PIDs remain. Another coordinator may update `agent-bridge` concurrently; if its installed hash changes after your verified swap, identify its source commit and leave a newer descendant in place. Do not restart the user's Carl session. Report exact commands/results.

Final message exactly report v2 YAML under 50 words, no fence/prose, with detail `/home/quartermeat/worktrees/agent-bridge-carl-v042-install/docs/tasks/carl-v042-install-report-2026-11-30.md`.
