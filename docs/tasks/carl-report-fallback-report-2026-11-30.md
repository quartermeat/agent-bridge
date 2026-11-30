# Carl report repair usage-limit fallback

Status: done. Continues halted Codex job `20261130T221024-3091179` (the task file records `usage_limit_exceeded`; I did not re-read its bridge record or event log). The partial staged work was kept. Nothing was committed or installed, and Carl was not run or restarted.

## Review result

The staged patch and the `carl perf` follow-up met the schema filtering, runtime denial, single retry and event counting requirements. The review found two gaps, both fixed:

1. **Gate failure could be hidden.** The retry also fired for a well-formatted `status: done` report whose detail file was missing or outside the worktree. The tool-free retry could not create the file, but could pass by changing `status` (which skips the detail check) or `detail`. The retry trigger now validates format only. The final job gate is unchanged and still checks the detail file. This narrows "invalid final report v2" in the original repair task to invalid formatting, matching its goal of repairing formatting while keeping gate failures visible.
2. **Raw result could be lost.** If the repair request failed, `result.txt` was never written. `turn()` now returns the first response with the error, and `runOllamaJob` saves it. The job stays `failed` or `halted`.

A format retry can still report a different `status` than the invalid first reply claimed. Report v2 validation checks structure and the detail file only, not claims.

## Changed files (against HEAD)

- `local_harness.go`: `run_command` omitted from tool schemas for task v1 EPM jobs that avoid commands, with runtime denial kept; one tool-free format retry; `report_repair` event and `report_repairs` perf count; the two fixes above.
- `local_harness_test.go`: fake Ollama tests for tool schemas, runtime denial, valid first (no retry), invalid then valid, invalid twice (raw result kept), ignored tool call on retry, and perf counting. Added: perf reading of events emitted by a real job turn (`skipped_lines: 0`, aggregate repair and request counts), no retry for a missing detail file, and raw result kept when the retry returns HTTP 500. The separate perf test covers the session count.
- `README.md`, `docs/OLLAMA-HARNESS.md`: updated for the behavior above.
- `VERSION`: `0.44.0` (main is at v0.43.0).
- This report.

Already staged when this job started and left unchanged: the other `docs/tasks/carl-report-*` task files and the earlier repair report. That report says `VERSION` 0.43.0, which this job supersedes. The event follow-up's report file (`carl-report-event-report-2026-11-30.md`) is not in this worktree.

## Checks

- `gofmt -l .`: pass (no output).
- `go test ./...`: pass (`ok agent-bridge`, 85.824s).
- `go vet ./...`: pass (no output).
- `git diff --check`: pass (no output).
- `git diff --cached --check`: pass (no output).

Tests use a fake Ollama server and temporary state directories. No real model or private archive was used. The two new limit cases were not run against the unfixed code.

## Open items

- The coordinator still needs to review, commit and tag v0.44.0. Changes are staged only.
- No live Carl run has exercised the retry.
