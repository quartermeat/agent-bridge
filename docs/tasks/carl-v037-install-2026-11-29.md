# Install Carl v0.37.0 user binaries

Role: coding worker. Fresh supervised job in its own worktree. Do not commit, restart any process, or request a real sudo password.

Goal: Build reviewed commit `070d571` and atomically install both `/home/quartermeat/.local/bin/carl` and `/home/quartermeat/.local/bin/agent-bridge` so future interactive and spawned sessions use the new admin handoff and logging.

Own `VERSION`, `docs/tasks/carl-v037-install-report-2026-11-29.md`, temporary build artifacts in this worktree, both installed binary paths, and unique backups of the old binaries. Avoid source edits, services, process termination, config, and other files. Build from the exact commit before editing `VERSION`; prepare it as `0.37.1` afterward for a documentation commit. The binary name controls argv[0] dispatch, so build/test each name. Verify tests/checks already passed in integration; a fresh build and read-only smoke commands (`carl perf --n 1`, `agent-bridge snapshot`) suffice here.

Record current binary hashes, owners, modes, and running Carl/bridge PIDs. Verify the built executable(s) and SHA-256. Make each backup with exclusive creation and matching old hash. Stage new copies in unique files in the destination directory, set owner `quartermeat:quartermeat` and executable mode before atomic replace, then fsync. On failure preserve old installed binaries. Verify post-install hashes, owners, modes, CLI smoke commands, and previously running PIDs. Do not ask the model to use admin tool or invoke sudo. Document exact commands/results and the fact that already-running processes retain old code.

Final message exactly report v2 YAML, 50 words or fewer, no fence or prose. Detail file: `/home/quartermeat/worktrees/agent-bridge-carl-v037-install/docs/tasks/carl-v037-install-report-2026-11-29.md`.
