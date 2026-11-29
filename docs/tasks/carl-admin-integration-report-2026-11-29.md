# Carl admin integration review — 2026-11-29

## Result

Prepared the reviewed Carl administrator handoff on the v0.36.0 base as v0.37.0. `VERSION` is `0.37.0`. The previously staged implementation and user documentation were preserved; no Go correction was needed from this review. No commit, tag, binary installation, Carl launch, or real sudo invocation was made.

## Review evidence

- Compared the combined diff against `HEAD` (`v0.36.0`) and the requirements in `docs/tasks/carl-admin-handoff-2026-11-29.md`.
- The tool rejects jobs, prompt-file sessions, noninteractive sessions, empty commands, and unavailable controlling terminals. It demands a fresh exact-command confirmation even with `--yes`; denied commands never start sudo.
- Production opens `/dev/tty`, stops the stdin scanner during a turn, starts sudo in a foreground process group with the terminal as standard input/output/error, and restores Carl's foreground group afterward. The command is passed as `-k -- /bin/sh -c COMMAND`; fake-sudo tests verify the arguments and exit status.
- Cancellation and deadline paths signal the sudo process group, wait for it, and return fixed status text. Fake-sudo tests check that the process is gone afterward.
- Privileged output is written only to the terminal. The fake-sudo sentinel test checks model messages, tool events, interactive output, audit, and persisted turn/event files. The audit retains the proposed command and fixed outcome; malformed arguments, including a password field, are omitted from it.
- README, harness documentation, and system prompt describe direct user request scope, native sudo confirmation, the job/prompt-file refusal, and continued EPM worker delegation.

## Checks

Run in this worktree after the staged handoff. All were repeated after the `VERSION` and report-only edits (the repeated Go test used the cache):

| Check | Result |
| --- | --- |
| `gofmt -l .` | Pass; no output |
| `go test ./...` | Pass; `ok agent-bridge 39.963s` |
| `go vet ./...` | Pass; no output |
| `git diff --check` | Pass; no output |
| `git diff --cached --check` | Pass; no output |

## Open verification

The automated handoff tests use fake sudo and file-backed terminal seams. They do not prove foreground ownership, native password entry, or signal forwarding under a real sudo policy and controlling TTY. Those remain for an authorized interactive smoke check after integration; this job was explicitly barred from running Carl or real sudo.
