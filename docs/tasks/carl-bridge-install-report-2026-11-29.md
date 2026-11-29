# Carl bridge binary installation report

Status: done. No commit was made. No process or service was restarted.

## Source and changes

- Worktree: `/home/quartermeat/worktrees/agent-bridge-carl-bridge-install`
- Build commit: `5b985b0569bbf749074045ae47cf2aa39b0c0023` (`v0.35.1: Record Carl binary installation`). `git status --short` initially showed only the existing untracked task file.
- Changed `VERSION` from `0.35.1` to `0.35.2` after building and testing the binary. No rebuild followed this edit.
- Built artifact: `./agent-bridge` (worktree temporary file, ignored by Git).
- Installation helper: `./install-agent-bridge.tmp.py` (worktree temporary file, untracked). It creates a unique backup without replacing any prior backup, stages a copy in the target directory, verifies the staged hash, and uses `os.replace` for atomic installation.
- Installed file: `/home/quartermeat/.local/bin/agent-bridge`.
- Backup: `/home/quartermeat/.local/bin/agent-bridge.backup-20261129T210917Z-2463375`.

## Commands and results

1. `git rev-parse HEAD` returned `5b985b0569bbf749074045ae47cf2aa39b0c0023`; `cat VERSION` returned `0.35.1` before the build.
2. `runuser -u quartermeat -- /home/quartermeat/.local/bin/go version` returned `go version go1.24.4 linux/amd64`. The checkout requires Go 1.24 and README documents `go build -o ~/.local/bin/agent-bridge .`.
3. `runuser -u quartermeat -- /home/quartermeat/.local/bin/go build -o ./agent-bridge .` exited 0. The executable was `quartermeat:quartermeat`, mode `755`, size `12094990`; SHA-256 `da7040f6330642e2ace0e0d25d8d2de76e7537019330ad56861c05a5c95ebbe1`.
4. `runuser -u quartermeat -- ./agent-bridge snapshot > /dev/null` exited 0 before installation. The executable was named `agent-bridge` to preserve argv[0] command dispatch.
5. `python3 install-agent-bridge.tmp.py` exited 0 after the VERSION edit. Before: installed SHA-256 `2f91a6c389b2846a66ca74bc24d1efe96cc6c068d3de342f801a1b4fe9a840c2`, uid/gid `1000:1000`, mode `775`, size `10934380`. The unique backup has this same hash, owner `quartermeat:quartermeat`, and mode `775`. After: installed SHA-256 `da7040f6330642e2ace0e0d25d8d2de76e7537019330ad56861c05a5c95ebbe1`, uid/gid `1000:1000`, mode `775`, size `12094990`.
6. `runuser -u quartermeat -- /home/quartermeat/.local/bin/agent-bridge snapshot > /dev/null` exited 0 after installation. `sha256sum ./agent-bridge /home/quartermeat/.local/bin/agent-bridge /home/quartermeat/.local/bin/agent-bridge.backup-20261129T210917Z-2463375` confirmed installed and built hashes match and backup matches the original.
7. `ps -p 1591,1592,1593,3537,2210819 -o pid=,user=,comm=` showed all five previously observed bridge/Carl process IDs still running. `git diff -- VERSION` showed only the planned version change.

Open items: none. The coordinator can review and integrate the VERSION change; the task file was already untracked before this job.
