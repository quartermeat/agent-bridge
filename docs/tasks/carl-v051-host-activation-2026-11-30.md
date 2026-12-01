# Carl v0.51.0 host activation

The owner authorized replacing the running interactive Carl whenever a new build is installed. The release script `docs/tasks/carl-v051-install.py` builds both binaries from a clean, exactly tagged checkout, preserves private backups, atomically installs and verifies the new binaries, then terminates the single interactive Carl process and launches the new binary in a fresh Xfce terminal with the same arguments and working directory. It does not restart Ollama or the game. Multiple interactive Carl processes cause the script to refuse choosing one.

This release's activation command is `python3 docs/tasks/carl-v051-install.py` from the Carl repository as `quartermeat`. The script is idempotent for an already installed build. It reads process environment only to relaunch the terminal and never prints it. The old session's chat history is not transferred to the new process. The install and restart results are recorded in the final handoff update.

The same build, backup, verify, and restart sequence is the default for future Carl releases. Restart only when the installed build changes. Do not leave a running interactive Carl on an older binary after installing a new one. If a restart fails, report it and restore or relaunch from the verified binary rather than claiming the update is active.

## Activation result

- v0.51.0 installed from tagged commit `475a488`; both installed binaries matched SHA-256 `32897a23ace8eb5faf4f310127bd036f18469e8db9d07f7bd1b28808188ad979`.
- Previous binaries were backed up privately under `~/.local/state/agent-bridge/carl-v0.51.0-backup-20261201T011242Z`.
- The script terminated interactive Carl PID 3764855 and launched PID 3859510 in a new terminal with `--model gpt-oss:20b --yes --write` and working directory `/home/quartermeat`.
- `agent-bridge snapshot` showed the new session ready on `gpt-oss:20b`; the StarRupture process remained running. No Ollama or game restart occurred.
- After activation, the script was tightened so running it again for an unchanged build preserves the session. That script-only adjustment is part of the v0.51.1 follow-up.
- v0.51.1 was installed from tag `v0.51.1`; both installed binaries matched SHA-256 `ea8b469c7f53c616b2230ca42a50babdb37428b81bc1e25ae161b6421c18aeb2`. Private backup: `~/.local/state/agent-bridge/carl-v0.51.1-backup-20261201T011414Z`.
- The changed build restarted Carl PID 3859510 as PID 3865323. A second installer run against the same tag printed `Build already installed; interactive Carl left running` and preserved PID 3865323.
- Final bridge snapshot showed Carl ready on `gpt-oss:20b`, StarRupture still running, and the Steinberger watchdog check exited zero. Both project repositories had clean worktrees at their matching tags.
