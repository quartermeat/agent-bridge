# Carl v0.48.0 host activation report

Status: done. No source code, running Carl, Ollama, game, or other service was restarted. No commit or tag was created. The unrelated pending `hardening-check` approval was untouched.

## Source and build

- Worktree: `/home/quartermeat/worktrees/agent-bridge-carl-v048-host`; `git status --short` was clean before work.
- `git rev-parse HEAD`, `git rev-parse v0.48.0^{}`, and `git rev-parse --verify eab74db^{commit}` each returned `eab74db1fe33249f0e427b81e62c78d5c8650394`. `git tag -v v0.48.0` confirmed an annotated tag pointing to that commit; it has no cryptographic signature, so `tag -v` exited 1.
- As `quartermeat`, with `PATH=/home/quartermeat/.local/bin:/usr/local/bin:/usr/bin:/bin`, ran `go build -o /home/quartermeat/.local/state/agent-bridge/carl-v048-build.O7mWVbDw/carl .` and the same command with output `agent-bridge`. Both exited 0. Both build outputs have SHA-256 `8ee137bc3ce72faa8036cf3e36654f406c5b1ffe166757d1ff6cfca6c98aa09d`.
- The private temporary build directory and temporary check files were removed after installed hash verification.

## Installation

At `20261130T235318Z`, as `quartermeat`, copied the two old binaries to private timestamped backups, set backup mode 700, copied each build output to a same-directory staging file, set staging mode 755, and used `mv -T` to replace each installed binary atomically. The installed binaries are owned by `quartermeat:quartermeat`, mode 755, and each has SHA-256 `8ee137bc3ce72faa8036cf3e36654f406c5b1ffe166757d1ff6cfca6c98aa09d`, exactly matching its build output.

| Backup | SHA-256 | Owner/mode |
| --- | --- | --- |
| `/home/quartermeat/.local/bin/.carl.backup-20261130T235318Z` | `1959f5b53db21afd746b3fbcd0fa5611aa8cb2a5962d98073d282943196ef975` | `quartermeat:quartermeat` 700 |
| `/home/quartermeat/.local/bin/.agent-bridge.backup-20261130T235318Z` | `a7271b49b0edb3c45c9106ad5bba385e908a645f567b206384538335b2b60c97` | `quartermeat:quartermeat` 700 |

## Checks and approval

User service commands ran as `quartermeat` with `XDG_RUNTIME_DIR=/run/user/1000` and `DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus`.

- `carl system-check`: exit 0; JSON `result: ok` at `2026-11-30T23:53:24.547855854Z`. Monitor age 2 seconds, Ollama OK, GPU free 1426 MiB, memory available 23907 MiB, home disk free 86394 MiB. No model inference was triggered.
- `carl system-check --latest`: exit 0 and returned that same JSON record. The private directory is owned by `quartermeat`, mode 700; `carl/system-check.jsonl` is owned by `quartermeat`, mode 600.
- `agent-bridge list`: exit 0, parsed as a JSON list of 293 jobs.
- The Python PyYAML validation attempt could not run because `yaml` is not installed. `agent-bridge schedule add /home/quartermeat/worktrees/agent-bridge-carl-v048-host/packaging/carl-system-check.yaml` validated and accepted the YAML; exit 0, request `schedule-e3258b05a65606aa75ce2234`.
- `agent-bridge approvals` showed that exact pending `add` request with ID `carl-system-check`, `on_calendar: hourly`, `/home/quartermeat/.local/bin/carl system-check`, and timeout `30s`. `agent-bridge approve schedule-e3258b05a65606aa75ce2234` exited 0. `agent-bridge schedule show carl-system-check` and `schedule list --json` returned the approved entry.
- Generated service and timer are owned by `quartermeat:quartermeat`, mode 600. Timer contains `OnCalendar=hourly` and `Persistent=true`; service runs `agent-bridge schedule run carl-system-check`. `systemd-analyze verify` on both generated units exited 0 without output.
- `systemctl --user show agent-bridge-schedule-carl-system-check.timer` reported `LoadState=loaded`, `ActiveState=active`, `UnitFileState=enabled`, and `NextElapseUSecRealtime=Mon 2026-11-30 19:00:00 EST`. `systemctl --user list-timers agent-bridge-schedule-carl-system-check.timer --no-pager` showed the same next trigger, six minutes away at inspection.

## Rollback

As `quartermeat`, first run `agent-bridge schedule remove carl-system-check`, inspect the resulting `agent-bridge approvals` entry, then run `agent-bridge approve REQUEST_ID` for that exact removal request. To restore the prior binaries for future launches, as `quartermeat`:

```sh
cp /home/quartermeat/.local/bin/.carl.backup-20261130T235318Z /home/quartermeat/.local/bin/.carl.restore
chmod 755 /home/quartermeat/.local/bin/.carl.restore
mv -T /home/quartermeat/.local/bin/.carl.restore /home/quartermeat/.local/bin/carl
cp /home/quartermeat/.local/bin/.agent-bridge.backup-20261130T235318Z /home/quartermeat/.local/bin/.agent-bridge.restore
chmod 755 /home/quartermeat/.local/bin/.agent-bridge.restore
mv -T /home/quartermeat/.local/bin/.agent-bridge.restore /home/quartermeat/.local/bin/agent-bridge
```

Open item: the first hourly timer run had not occurred at inspection time. Check it after 19:00 EST with `carl system-check --latest`, `systemctl --user list-timers agent-bridge-schedule-carl-system-check.timer`, and the user journal for the service.
