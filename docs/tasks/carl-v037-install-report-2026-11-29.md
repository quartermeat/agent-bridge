# Carl v0.37.0 binary installation report

Status: done. Built and installed from reviewed commit `070d571cd47fe8d3301c1d8c869074ed7a01bb7c`. No commit, service restart, process termination, sudo, or source edit occurred. The only tracked edit is `VERSION` from `0.37.0` to `0.37.1`, prepared after the binary build for a later documentation commit.

## Build and checks

- Preflight: `git rev-parse HEAD` returned `070d571cd47fe8d3301c1d8c869074ed7a01bb7c`; `cat VERSION` returned `0.37.0`.
- Build commands, run as `quartermeat` with `HOME=/home/quartermeat` and `/home/quartermeat/.local/bin` in `PATH`: `go build -o .install-build/carl/carl .` and `go build -o .install-build/agent-bridge/agent-bridge .`. Both passed. An initial build attempt failed because the temporary directory was root-owned; I changed ownership of only `.install-build` and reran successfully.
- Both built files were executable, owned by `quartermeat:quartermeat`, mode `755`, size `12281384`, SHA-256 `296c5d745e31dcde037721887ff19af63ee39c87950c3edf31a4acb92deb4fa7`. `cmp -s` returned 0. Separate paths with exact command names tested argv[0] dispatch.
- Before installation, `runuser -u quartermeat -- env HOME=/home/quartermeat .install-build/carl/carl perf --n 1` returned JSON v1, one completed turn, healthy event and summary sources. `runuser -u quartermeat -- env HOME=/home/quartermeat .install-build/agent-bridge/agent-bridge snapshot` returned snapshot v1 successfully.
- Integration tests were already reported passed by the task specification; no new test suite run was requested for this installation.

## Installed files and backups

The temporary installation script `.install-build/install.py` checked the installed preflight hashes and both build hashes, created each backup exclusively, copied new binaries to unique files beside the installed paths, set owner and preserved mode, fsynced file data and the destination directory, then used `os.replace` for each final path. It contained rollback for an error after replacement. The script exited 0.

| Command | Old SHA-256 | New SHA-256 | Owner, mode | Backup |
| --- | --- | --- | --- | --- |
| `/home/quartermeat/.local/bin/carl` | `42c6804cf19a815030ee17ef51cbc42c3e0722126307808c55fcdfec9b488822` | `296c5d745e31dcde037721887ff19af63ee39c87950c3edf31a4acb92deb4fa7` | `quartermeat:quartermeat`, `755` | `/home/quartermeat/.local/bin/.carl.pre-v0.37.0.2543059-a2327d81d5d5f101.bak` |
| `/home/quartermeat/.local/bin/agent-bridge` | `da7040f6330642e2ace0e0d25d8d2de76e7537019330ad56861c05a5c95ebbe1` | `296c5d745e31dcde037721887ff19af63ee39c87950c3edf31a4acb92deb4fa7` | `quartermeat:quartermeat`, `775` | `/home/quartermeat/.local/bin/.agent-bridge.pre-v0.37.0.2543059-a2327d81d5d5f101.bak` |

Post-install `sha256sum` and `stat` confirmed both new hashes and owners/modes. Both backups retained their corresponding old hashes and owners/modes.

## Post-install verification

- `runuser -u quartermeat -- env HOME=/home/quartermeat /home/quartermeat/.local/bin/carl perf --n 1` passed: JSON v1, one completed turn, both sources `ok`, zero skipped lines.
- `runuser -u quartermeat -- env HOME=/home/quartermeat /home/quartermeat/.local/bin/agent-bridge snapshot` passed: snapshot v1 at `2026-11-29T21:25:04Z`, 8 agents, 16 jobs.
- `ps -o pid,lstart,cmd -p 1591,1592,1593,3537,2210819` showed the same five PIDs and original start times before and after replacement: launcher 1591, local-model keep 1592, daemon 1593, watch 3537, Carl 2210819. Already-running processes retain old executable code; new sessions use the installed binaries.

Temporary build artifacts remain under `.install-build/` for coordinator review; a cleanup command was rejected by the execution safeguard. The preexisting untracked task file was left intact. Open items: coordinator may remove the temporary artifacts after review.
