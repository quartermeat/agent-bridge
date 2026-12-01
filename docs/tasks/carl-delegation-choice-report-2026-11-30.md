# Carl delegation choice worker report

## Changed files

- `local_harness.go`: EPM prompt now compares direct implementation and verification time with supervised worker setup, communication, wait, and review time. It retains authorization, checks, review, launch approval, and administrative handoff guidance. Audit entries use `epm_direct_tool_use` for EPM command and file tool attempts instead of `epm_violation`.
- `local_harness_test.go`: verifies prompt choice guidance and neutral audit marker for successful and denied EPM calls, with arguments and outcomes preserved.
- `docs/OLLAMA-HARNESS.md`: documents the owner correction, direct tool audit semantics, and historical field transition.

## Checks

- `gofmt -l local_harness.go local_harness_test.go`: pass, no output.
- Focused harness tests for audit, prompt, task tool schema, and coder delegation guard: pass.
- `go test ./...`: pass (`ok agent-bridge 135.928s`).
- `go vet ./...`: pass, no output.
- `git diff --check`: pass, no output.

## Open items

- Existing `audit.jsonl` entries retain the historical `epm_violation` field. New entries use `epm_direct_tool_use`.
- No commit or deployment was made; integration remains with the coordinator.
