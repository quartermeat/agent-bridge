# Carl v0.51.0 host activation

The owner authorized replacing the running interactive Carl whenever a new build is installed. The release script `docs/tasks/carl-v051-install.py` builds both binaries from a clean, exactly tagged checkout, preserves private backups, atomically installs and verifies the new binaries, then terminates the single interactive Carl process and launches the new binary in a fresh Xfce terminal with the same arguments and working directory. It does not restart Ollama or the game. Multiple interactive Carl processes cause the script to refuse choosing one.

This release's activation command is `python3 docs/tasks/carl-v051-install.py` from the Carl repository as `quartermeat`. The script is idempotent for an already installed build. It reads process environment only to relaunch the terminal and never prints it. The old session's chat history is not transferred to the new process. The install and restart results are recorded in the final handoff update.

The same build, backup, verify, and restart sequence is the default for future Carl releases. Do not leave a running interactive Carl on an older binary after installing a new one. If a restart fails, report it and restore or relaunch from the verified binary rather than claiming the update is active.
