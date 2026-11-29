# Carl v0.35.0 installation report

Status: partial. The reviewed binary was built and verified, but the user binary could not be installed because `/home/quartermeat/.local/bin` is read-only in this worker sandbox. The installed binary remains intact. No install rename was attempted.

## Changed files and artifacts

- `VERSION`: prepared `0.35.1` for the later documentation/integration commit. The binary was built before this edit, from commit `765d94adeec3cd2f676decf2708027b103fa470c` (`v0.35.0`).
- `carl`: executable build artifact in this worktree. SHA-256: `42c6804cf19a815030ee17ef51cbc42c3e0722126307808c55fcdfec9b488822`.
- This report. No source files changed; no commit made.

## Checks and commands

- `go build -o ./carl-install-build .`: failed because the default Go cache is read-only. Retried with `GOCACHE=/tmp/carl-install-go-cache` and succeeded. The temporary `carl-install-build` was removed after rebuilding with the correct executable name.
- `GOCACHE=/tmp/carl-install-go-cache go build -o ./carl .`: passed. The executable name matters because command routing uses `argv[0]`.
- `./carl perf --n 1`: passed; emitted valid one-line JSON with version `1`, aggregate metrics, and no audit payload. Sources were reported as missing and counts were zero.
- `sha256sum ./carl /home/quartermeat/.local/bin/carl`: built artifact `42c6804cf19a815030ee17ef51cbc42c3e0722126307808c55fcdfec9b488822`; installed binary `2f91a6c389b2846a66ca74bc24d1efe96cc6c068d3de342f801a1b4fe9a840c2`.
- `cp -p -n /home/quartermeat/.local/bin/carl /home/quartermeat/.local/bin/carl.pre-v0.35.0-2026-11-29`: failed with `Read-only file system`. No backup was created and the existing binary was untouched.
- `ps -p 2210819 -o pid,comm,args`: no process found, both before and after the build. The process had exited before this worker attempted installation; it was not stopped by this worker.

## Open items

- In a context with user-bin write access, back up the existing binary without overwriting a prior backup, copy `./carl` to a private temporary file in the destination directory, preserve executable permissions, and atomically rename it to `/home/quartermeat/.local/bin/carl`.
- Verify installed hash matches the artifact and run `/home/quartermeat/.local/bin/carl perf --n 1` afterward. PID 2210819 cannot be confirmed running because it was already absent.
