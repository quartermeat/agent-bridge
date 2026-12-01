# Steinberger scanner timeout repair (2026-11-30)

Role: coding worker. No commit or tag created.

## Changed files

- `repo-attention.service`: `MemoryMax=2G`, `CPUQuota=100%`, `TimeoutStartSec=300`; retain `Type=oneshot`, low scheduling priority, sandbox, and user scope.
- `VERSION`: 0.3.2 to 0.3.3 for the coordinator's eventual versioned commit.

## Evidence and tradeoff

Previous failed scan: `Result=timeout`, 120-second limit, 11.880 seconds CPU, 160 MiB memory peak, 984.8 MiB swap peak. The 10% CPU quota and memory pressure together prevented completion. The successful scan covered 215 repositories in roughly four seconds, with 3.797 seconds CPU, 1,318,834,176 bytes (1.23 GiB) memory peak and zero swap. A 2 GiB cap leaves roughly 0.77 GiB headroom; one CPU and five minutes remain hard bounds. Higher transient memory/CPU use is the cost of completing scans promptly.

## Checks and activation

- `systemd-analyze --user verify /home/quartermeat/worktrees/repo-attention-steinberger-timeout/repo-attention.service`, under the quartermeat user with `XDG_RUNTIME_DIR` and `DBUS_SESSION_BUS_ADDRESS`: pass.
- `git diff --check` and exact diff review: pass; only the service and version changed before report creation.
- Installed canonical unit to `/home/quartermeat/.config/systemd/user/repo-attention.service` after preserving `/home/quartermeat/.config/systemd/user/repo-attention.service.before-steinberger-timeout-20261130`. Installed owner `quartermeat:quartermeat`, mode `0644`; `cmp` against worktree: pass.
- `systemctl --user daemon-reload`: pass.
- `systemctl --user start repo-attention.service`: pass. `systemctl show`: `Result=success`, `ExecMainStatus=0`, `ActiveState=inactive`, `MemoryPeak=1318834176`, `MemorySwapPeak=0`, `CPUUsageNSec=3796781000`.
- Journal confirms `scanned 215 repositories` and `Finished repo-attention.service` at 19:48:46 EST.
- `repo-attention --watchdog` under quartermeat with user bus environment: exit 0. Both `repo-attention.timer` and `steinberger-wd.timer` report active.
- Go tests/vet: not applicable; no Go source changed.

## Open items

None for scanner health. Initial watchdog check launched without user bus variables and entered the notification path; its own process and `notify-send` child were stopped, then the check was rerun with the correct environment. Carl, game, and Ollama processes were not restarted or stopped.
