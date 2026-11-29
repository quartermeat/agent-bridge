# Carl interactive administrator handoff report

Status: done. Branch `worker/carl-admin` remains uncommitted for coordinator review.

## Changed files

- `local_harness.go`: Added `request_admin_command` to Carl's tool schema, strict argument parsing, interactive and prompt-file guards, controlling-terminal check, unconditional per-action confirmation, and `/usr/bin/sudo -k -- /bin/sh -c COMMAND` with terminal stdin/stdout/stderr. The model receives only fixed outcomes and exit status. Cancellation sends signals to the sudo process group and waits for it. The interactive input scanner stops reading while a turn runs so it cannot consume sudo's password entry. Invalid administrative arguments are omitted from audit records.
- `local_harness_test.go`: Added fake-sudo coverage for denial, `--yes`, job/prompt-file/noninteractive/no-TTY refusal, exact argument order and command, nonzero exit, timeout/cancellation with child reaping, and absence of privileged stdout/stderr sentinels from model messages, tool events, audit outcomes, lifecycle events, summaries, and interactive harness output. Tests never invoke real sudo.
- `README.md` and `docs/OLLAMA-HARNESS.md`: Documented current user-level access, interactive approval and native sudo prompt, no administrative handoff in jobs or prompt-file runs, and continued EPM delegation for project code.
- `VERSION`: Prepared `0.36.0` for integration.

## Checks

| Command | Result |
| --- | --- |
| `gofmt -l .` | Pass; no output |
| `go test ./...` | Pass; `ok agent-bridge` |
| `go vet ./...` | Pass; no output |
| `git diff --check` | Pass; no output |

## Open items and integration notes

- No real sudo command, password entry, process restart, or sudo policy change was performed. The coordinator can review the terminal behavior in a future interactive Carl launch.
- The proposed command remains an audit argument, consistent with existing tool audit behavior. Privileged output and terminal input are never copied into that audit entry.
- This worktree was not committed, tagged, pushed, or merged.
