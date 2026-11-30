# Carl v0.42.0 binary installation report

Status: done. No commit, process restart, sudo, or source edit.

## Source and build

- Worktree: `/home/quartermeat/worktrees/agent-bridge-carl-v042-install`, branch `worker/carl-v042-install`.
- `git rev-parse HEAD` and `git rev-parse --verify v0.42.0^{commit}` both returned `3861df5193dc7367f6f275616bd49d1cbe95648c`; initial `VERSION` was `0.42.0`.
- Initial `git status --porcelain=v1` showed only the coordinator's untracked task file. It was preserved.
- `runuser -u quartermeat -- /home/quartermeat/.local/bin/go version` returned `go version go1.24.4 linux/amd64`.
- Built as `quartermeat` with `runuser -u quartermeat -- /home/quartermeat/.local/bin/go build -o .task/carl .` and the same command using `-o .task/agent-bridge`. Both exited 0.
- `sha256sum .task/{carl,agent-bridge}` returned `ccfc275da97d1d7e380fd48fe2bdeb9437c6cde060785b5c3b870ebe89e9d34a` for each. Both files were `quartermeat:quartermeat`, mode `755`, size `12482032`.
- Staged dispatch checks as `quartermeat`: `.task/carl perf --n 1` and `.task/agent-bridge snapshot` each exited 0 with JSON output.

## Installation

- Original installed hashes: `carl` `ca02e10f3793961f0705727a875974ac28f15f87e081a24e6e860094ea2abd92`; `agent-bridge` `2810f1b31f6b07bfa27a5af87b8823775fbe1bc1dfae1b1a52ff1f746cc58282`. Both original files were `quartermeat:quartermeat`, mode `755`.
- `runuser -u quartermeat -- python3 .task/install.py` exited 0. It checked the exact source and original hashes, created exclusive backups and stages in `/home/quartermeat/.local/bin`, verified SHA-256, owner, group, and mode, fsynced files and the directory, checked the originals again, then used `os.replace` for each binary and fsynced the directory. On a swap failure, it restores the original from backup if the destination still matches the new hash.
- Retained backups:
  - `/home/quartermeat/.local/bin/.carl.v042-install-0d1871251b0f426686a4d0a33b3453ad.backup` (original Carl hash above).
  - `/home/quartermeat/.local/bin/.agent-bridge.v042-install-0d1871251b0f426686a4d0a33b3453ad.backup` (original bridge hash above).
- Final `sha256sum` of both backups matched their respective originals. Final `sha256sum /home/quartermeat/.local/bin/{carl,agent-bridge}` returned `ccfc275da97d1d7e380fd48fe2bdeb9437c6cde060785b5c3b870ebe89e9d34a` for each, including a second check after smoke testing. `stat` reported `quartermeat:quartermeat`, mode `755` for installed files and backups. No later bridge replacement was observed.
- After the build and installation, `VERSION` was changed to `0.42.1` for the coordinator's integration commit. No commit was made.

## Post-install checks and process preservation

- As `quartermeat`, `/home/quartermeat/.local/bin/carl perf --n 1` exited 0 and parsed as JSON version 1, filter `n=1`, events status `ok`.
- As `quartermeat`, `/home/quartermeat/.local/bin/agent-bridge snapshot` exited 0 and parsed as JSON version 1 with timestamp `2026-11-30T21:59:44.964343732Z` and six agents.
- Previously running process PIDs `1591`, `1592`, `1593`, `3537`, `2736131`, `2966886`, `2966947`, `2978471` (Carl), and `2978948` were all still present with the same command names after installation. No signal or restart command was issued.
- Final tracked diff: only `VERSION` from `0.42.0` to `0.42.1`. Untracked files: the preserved task and this report. Temporary build files and installer are under ignored `.task/`.

Open items: none for this installation. The coordinator owns review and integration.
