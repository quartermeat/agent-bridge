# Carl observability report, 2026-11-29

Status: done. Nothing was committed or installed, and no Carl process was restarted or touched.

## Changed files

- `local_harness.go`: adds `carl/events.jsonl`, `carl perf`, and a `turn` ID in `turns.jsonl`. Both logs now share one append helper (bounded lock wait, torn-line repair, failed-write rollback). Job logging warnings go to the job's `stderr.log`. `carl --help` lists the subcommands. `audit.jsonl` code is unchanged.
- `main.go`: dispatches `carl perf`.
- `local_harness_test.go`, `main_test.go`: new tests.
- `README.md`, `docs/OLLAMA-HARNESS.md`: usage, examples, schema, and the durability tradeoff.
- `VERSION`: 0.35.0.
- This report.

## Checks

| Check | Result |
| --- | --- |
| `gofmt -l .` | pass, no output (after formatting two files) |
| `go test ./...` | pass on the final code; `-count=3` also passed before the last session-ID limit fix |
| `go vet ./...` | pass |
| `git diff --check` | pass |

Tests cover event order and correlation (success, tool calls, repeated calls, model errors, truncated stream, cancellation during a model request and a tool), both loop guards, absence of a secret sentinel and cwd from events and report, permissions and valid JSONL with 12 concurrent writers (goroutines with separate file descriptors, not separate processes), unwritable and locked logs, report aggregation and filtering, missing, torn, tampered and truncated logs, and CLI dispatch. Timeout and stall categories have no dedicated event assertions.

## Findings and limits

- The `loop_limit` outcome is effectively unreachable: a forced request returns, with at most one empty-reply retry. It is left in place and has no test. The real limits are logged as `loop_guard` events (`iteration_limit`, `repeated_calls`) and counted under `loop_guards`; the turn usually ends `completed`.
- Interactive session IDs (existing format) include the sanitized model name, so events and report carry it there. `turns.jsonl` still holds model and cwd, as before; the report outputs neither as a field.
- Tool errors are detected by the existing `error:` result prefix, so file or command output starting with it counts as an error.
- Tool and turn times include interactive confirmation waits.
- Only `turn_end` and the summary are synced to disk; power loss can lose other recent events. Each append waits at most 1 s for the lock, but disk I/O itself has no time limit.
- A killed process leaves its turn `incomplete`, which looks the same as a running turn.
- Logs are not rotated. The report reads the newest 32 MiB of each.
- Turns from before 0.35.0 appear from summaries only, without tool names or request latency.

## Open items

- The coordinator's live end-to-end test is still to be run.
- An already running Carl keeps its old binary and writes no events until it is launched again with a new build. `carl perf` also needs the new build.
- `main` is reported to be at 0.34.0 with unrelated files; check for `README.md` and `VERSION` conflicts when merging.

## Artifacts

No build artifacts. The changes are uncommitted in this worktree.
