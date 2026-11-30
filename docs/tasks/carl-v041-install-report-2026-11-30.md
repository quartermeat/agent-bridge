# Carl v0.41.0 binary installation report

Status: partial due to a concurrent installation after my verified swap. Built reviewed commit `55f6e7f676f6d8752b33fd99e033457f76a67e27` as `quartermeat`; installed both commands as `quartermeat` without sudo, service restarts, process termination, or a commit. Prepared `VERSION` as `0.41.1` after building, as assigned.

## Files and checks

| File | Before SHA-256 | After SHA-256 | After owner/mode |
| --- | --- | --- | --- |
| `/home/quartermeat/.local/bin/carl` | `296c5d745e31dcde037721887ff19af63ee39c87950c3edf31a4acb92deb4fa7` | `ca02e10f3793961f0705727a875974ac28f15f87e081a24e6e860094ea2abd92` | `quartermeat:quartermeat`, `755` |
| `/home/quartermeat/.local/bin/agent-bridge` | `4002d4735ab15506dc3d9025510fc9e00d1f67e3c427140c46ccd1065b64472c` | `ca02e10f3793961f0705727a875974ac28f15f87e081a24e6e860094ea2abd92` immediately after my install; later `2810f1b31f6b07bfa27a5af87b8823775fbe1bc1dfae1b1a52ff1f746cc58282` | `quartermeat:quartermeat`, `755` |

Backups were created with `O_EXCL`, fsynced, and hash verified before replacement:

| Backup | SHA-256 | Owner/mode |
| --- | --- | --- |
| `/home/quartermeat/.local/bin/.carl.pre-v041-1796075381151719793-2964733` | `296c5d745e31dcde037721887ff19af63ee39c87950c3edf31a4acb92deb4fa7` | `quartermeat:quartermeat`, `755` |
| `/home/quartermeat/.local/bin/.agent-bridge.pre-v041-1796075381151719793-2964733` | `4002d4735ab15506dc3d9025510fc9e00d1f67e3c427140c46ccd1065b64472c` | `quartermeat:quartermeat`, `775` |

Commands and results:

1. `git rev-parse HEAD` → reviewed `55f6e7f676f6d8752b33fd99e033457f76a67e27`; `cat VERSION` before build → `0.41.0`.
2. `runuser -u quartermeat -- env PATH=/home/quartermeat/.local/bin:/usr/bin:/bin go build -o .carl-v041-build/carl .` → exit 0.
3. The same command with `-o .carl-v041-build/agent-bridge` → exit 0. Both outputs were owned by `quartermeat:quartermeat`, mode `755`, hash `ca02e10f3793961f0705727a875974ac28f15f87e081a24e6e860094ea2abd92`; `cmp -s` → exit 0.
4. `runuser -u quartermeat -- ./.carl-v041-build/carl perf --n 1` → exit 0, valid JSON with `"v":1`, `"filter":{"n":1}` and both sources `ok`.
5. `runuser -u quartermeat -- ./.carl-v041-build/agent-bridge snapshot` → exit 0, valid version 1 snapshot JSON.
6. `runuser -u quartermeat -- python3 .carl-v041-build/install.py` → exit 0. The script checked preinstall hashes, executable modes and ownership; created exclusive backups and stages inside the destination directory; set stage mode `755`; verified staged hashes and owners; used `os.replace` per binary and fsynced the destination directory. It includes rollback from verified backups on any replacement or postinstall verification failure.
7. `sha256sum` and `stat -c '%n %U:%G %a %s %i'` for installed files and backups → hashes, owners and modes in tables above.
8. `runuser -u quartermeat -- /home/quartermeat/.local/bin/carl perf --n 1` → exit 0, valid JSON with both sources `ok`.
9. `runuser -u quartermeat -- /home/quartermeat/.local/bin/agent-bridge snapshot > /dev/null` → exit 0.

Preinstall observed PIDs: bridge `1591`, `1592`, `1593`, `3537`, `2736131`, `2736564`, `2736566`, `2949685`; Carl `2937067`. All were still listed after the install. Additional bridge jobs and snapshots started independently. Existing processes retain their old mapped executable; only fresh launches use the installed v0.41.0 build and its interactive context loading.

The temporary build directory was removed after verifying both installed binaries and backups. A final hash check then found `agent-bridge` had been replaced independently at 2026-11-30 16:49:52 EST. `go version -m` identifies that current bridge as clean commit `23402b68f2acfa6b4367f5684b4621557d7137c9`, `v0.41.1`. Main has advanced to that commit and `VERSION=0.41.1`. I left the newer binary in place and did not restart any process. The current Carl binary still matches my reviewed v0.41.0 build.

Open items: the coordinator should reconcile this worktree's `VERSION=0.41.1` with main's already committed version before any later documentation commit; verify the concurrently installed bridge is intended. No full interactive Carl session was launched or restarted. The task prompt is preexisting and untracked; it was not modified.
