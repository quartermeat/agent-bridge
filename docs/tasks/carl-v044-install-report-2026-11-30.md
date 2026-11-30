# Carl and agent-bridge v0.44.0 host install

Status: done on 2026-11-30 UTC. No processes or services were restarted; no commit was made.

## Source and build

- Worktree: `/home/quartermeat/worktrees/agent-bridge-carl-v044-install`.
- `git rev-parse HEAD` and `git rev-parse v0.44.0^{}` both returned `836f1ecb2f6f5e8301afb8bd50c00d81b076ec18` before building.
- Per README, built the root package twice as `quartermeat`: `go build -o .install-build/carl .` and `go build -o .install-build/agent-bridge .`. Both exited 0. The output filename selects the CLI entry point; the build bytes are identical.
- `go test ./...` was already passed in integration, as stated in the task, and was not repeated here.

## Installed files

| Path | SHA-256 | Owner | Mode | Bytes |
| --- | --- | --- | --- | ---: |
| `/home/quartermeat/.local/bin/carl` | `1959f5b53db21afd746b3fbcd0fa5611aa8cb2a5962d98073d282943196ef975` | `quartermeat:quartermeat` | `755` | 12526100 |
| `/home/quartermeat/.local/bin/agent-bridge` | `1959f5b53db21afd746b3fbcd0fa5611aa8cb2a5962d98073d282943196ef975` | `quartermeat:quartermeat` | `755` | 12526100 |

`sha256sum` confirmed each installed file matches its corresponding build output. Files were staged in the destination directory and renamed into place after both existing binaries had been backed up.

## Backups and restoration

The backups are owned by `quartermeat:quartermeat` and mode `700`; their SHA-256 values match the preinstall binaries.

| Backup | SHA-256 |
| --- | --- |
| `/home/quartermeat/.local/bin/.carl.backup-20261130T222529Z` | `ccfc275da97d1d7e380fd48fe2bdeb9437c6cde060785b5c3b870ebe89e9d34a` |
| `/home/quartermeat/.local/bin/.agent-bridge.backup-20261130T222529Z` | `0c35033cb12da05d810a7655b8fd7ea55cbd577c9d98618855fb2a1c951ffcbc` |

To restore the previous binaries for future launches, run as `quartermeat`:

```sh
cp /home/quartermeat/.local/bin/.carl.backup-20261130T222529Z /home/quartermeat/.local/bin/.carl.restore
chmod 755 /home/quartermeat/.local/bin/.carl.restore
mv /home/quartermeat/.local/bin/.carl.restore /home/quartermeat/.local/bin/carl
cp /home/quartermeat/.local/bin/.agent-bridge.backup-20261130T222529Z /home/quartermeat/.local/bin/.agent-bridge.restore
chmod 755 /home/quartermeat/.local/bin/.agent-bridge.restore
mv /home/quartermeat/.local/bin/.agent-bridge.restore /home/quartermeat/.local/bin/agent-bridge
```

## Checks

- Installed `carl perf --n 1`, run as `quartermeat`: exit 0 and valid JSON summary (`v: 1`).
- Installed `agent-bridge list`, run as `quartermeat`: exit 0 and JSON job list. This is a read-only CLI check. `agent-bridge version` and `agent-bridge --help` are unsupported by this version (both returned `unknown command`), so `list` was used as the specified safe equivalent.
- `stat` confirmed installed owner/mode and private backup owner/mode as listed above.
- `sha256sum` confirmed installed/build identity and backup/preinstall identity.

Open items: none.
