# Carl EPM tool filtering and report repair

Status: done. No commit created and Carl was not run.

## Changed files

- `local_harness.go`: omitted `run_command` from each model tool schema for task v1 EPM jobs with explicit `avoid: [commands]` or `avoid: [run_command]`; retained the runtime rejection. Added one tool-free final-report correction request, a payload-free `report_repair` event, and same-turn request/token accounting.
- `local_harness_test.go`: fake Ollama coverage for tool schemas, runtime rejection, valid and invalid report retries, raw result preservation, token counts, no retry for valid reports, compatibility cases, and ignored tool calls on repair.
- `README.md` and `docs/OLLAMA-HARNESS.md`: documented the model-facing filter and bounded repair behavior.
- `VERSION`: prepared `0.43.0` as requested.
- This report.

## Checks

- `gofmt -l .`: pass (no output).
- `go test ./...`: pass (`ok agent-bridge`, 69.373s).
- `go vet ./...`: pass (no output).
- `git diff --check`: pass (no output).

## Open items

None. The coordinator should review the diff and confirm `0.43.0` still advances main before integration.
