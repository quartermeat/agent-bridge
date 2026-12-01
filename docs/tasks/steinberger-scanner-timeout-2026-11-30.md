Role: coding worker

Goal: Restore the user-scoped repo-attention scan so Steinberger watchdog stops reporting a failed timer.

Evidence: after a root-owned Carl report's readability was corrected, repo-attention scanned several repos but hit its 120-second TimeoutStartSec; memory peak was 160M plus ~985M swap, CPU 11.88s in 120s. Installed unit currently has MemoryMax=160M, CPUQuota=10%, TimeoutStartSec=120. Current repo-attention version 0.3.2. User asked whether to restart Carl after the watchdog alert; the scanner failure is separate from Carl.

Own: repo-attention repository's `repo-attention.service`, `VERSION`, tests only if needed, and your report in worktree. Avoid source code unless evidence requires it; avoid unrelated services, Carl process, and private state. Work in isolated worktree. Choose bounded resource limits that let ~50 tracked repositories and a 100M private state scan complete while keeping service one-shot and user-scoped. Increase only what is needed; document tradeoff. Do not commit. Inspect project AGENTS.md.

Checks: Go tests and vet if code changes; `systemd-analyze --user verify` changed unit; review exact diff; install changed unit to `~/.config/systemd/user/` with backup and verify owner/mode; `systemctl --user daemon-reload`; start `repo-attention.service` and wait to completion; inspect `systemctl show` Result, CPU/memory usage, journal; run `repo-attention --watchdog` and verify zero exit, `steinberger-wd.timer` active. Do not restart Carl/game/Ollama. Keep the report in this Carl project via the worktree report and project copy by coordinator.

Report final exactly report v2 YAML, <=50 words, with detail absolute path. Detail file must list changed files, checks/results, backup, live service result, any open items. No commit or tag; coordinator reviews and integrates.
