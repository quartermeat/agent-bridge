# Carl v0.35.0 host install report

Status: done. No commit made. No process was stopped or restarted; no model turn was launched.

## Changed paths

- `/home/quartermeat/.local/bin/carl`: atomically replaced with the reviewed binary; mode `755`, owner `quartermeat:quartermeat`.
- `/home/quartermeat/.local/bin/carl.backup-6786567f2dce41c1a979be3f7a20d93d`: non-overwriting backup of the prior binary; original mode `775`, owner corrected to `quartermeat:quartermeat`.
- This report file. The install's unique temporary file was removed.

## Commands and results

1. `git rev-parse HEAD && git status --short --branch && stat -c '%A %a %s %n' carl && sha256sum carl` in `/home/quartermeat/worktrees/agent-bridge-carl-install`: exit 0; commit `765d94adeec3cd2f676decf2708027b103fa470c`; source executable (`700`, 12,094,982 bytes); SHA-256 `42c6804cf19a815030ee17ef51cbc42c3e0722126307808c55fcdfec9b488822`. The source worktree had pre-existing changes, which were untouched.
2. `stat -c '%A %a %s %n' /home/quartermeat/.local/bin/carl; sha256sum /home/quartermeat/.local/bin/carl; pgrep -a -u quartermeat -f '(^|/)carl([[:space:]]|$)'`: installed mode `775`, 10,934,380 bytes, SHA-256 `2f91a6c389b2846a66ca74bc24d1efe96cc6c068d3de342f801a1b4fe9a840c2`; running PID `2210819 carl`.
3. Installation ran with `python3 - <<'PY'` in the host worktree. It checked the exact source commit, executable regular file, and expected source hash; opened a UUID backup with exclusive creation (`xb`), copied and fsynced the old binary, preserved its mode, and checked its hash. It copied the reviewed source into `tempfile.mkstemp(prefix='.carl.install-', dir=destination.parent)`, fsynced it, set mode `755`, checked its hash, then called `os.replace(temp, destination)` and fsynced the directory. The command exited 0 and printed: `{"commit": "765d94adeec3cd2f676decf2708027b103fa470c", "source_sha256": "42c6804cf19a815030ee17ef51cbc42c3e0722126307808c55fcdfec9b488822", "old_sha256": "2f91a6c389b2846a66ca74bc24d1efe96cc6c068d3de342f801a1b4fe9a840c2", "backup": "/home/quartermeat/.local/bin/carl.backup-6786567f2dce41c1a979be3f7a20d93d", "backup_sha256": "2f91a6c389b2846a66ca74bc24d1efe96cc6c068d3de342f801a1b4fe9a840c2", "installed_sha256": "42c6804cf19a815030ee17ef51cbc42c3e0722126307808c55fcdfec9b488822", "installed_mode": "0o755"}`.
4. `/home/quartermeat/.local/bin/carl perf --n 1` through a Python subprocess: exit 0; stdout parsed as a JSON object with `v: 1`; stderr empty. Its telemetry sources reported `missing` and zero turns, which is valid output for the current state.
5. `ps -p 2210819 -o pid=,stat=,comm=,args=; pgrep -a -u quartermeat -f '(^|/)carl([[:space:]]|$)'`: PID `2210819 Sl+ carl carl` remained running.
6. On review, `stat -c '%U:%G %u:%g %a %n'` showed both new files owned by `root:root`. Ran `chown quartermeat:quartermeat /home/quartermeat/.local/bin/carl /home/quartermeat/.local/bin/carl.backup-6786567f2dce41c1a979be3f7a20d93d`: exit 0.
7. Repeated `stat -c '%U:%G %u:%g %a %n'` and `sha256sum` on both files: installed binary `quartermeat:quartermeat 1000:1000 755`, SHA-256 `42c6804cf19a815030ee17ef51cbc42c3e0722126307808c55fcdfec9b488822`; backup `quartermeat:quartermeat 1000:1000 775`, SHA-256 `2f91a6c389b2846a66ca74bc24d1efe96cc6c068d3de342f801a1b4fe9a840c2`.
8. Repeated `ps -p 2210819 -o pid=,stat=,comm=,args=; pgrep -a -u quartermeat -f '(^|/)carl([[:space:]]|$)'`: PID `2210819 Sl+ carl carl` remained running. Repeated the `perf --n 1` JSON check: `exit_code=0 json_type=dict v=1`.

Open items: none for this install. The pre-existing running process was preserved, so this report does not claim it loaded the new binary.
