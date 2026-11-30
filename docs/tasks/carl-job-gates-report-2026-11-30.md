# Carl task v1 gates — worker report

## Changes

- `local_harness.go`: Enforced explicit EPM `avoid` command restrictions before execution; checked EPM document writes against canonical, exact owned paths; validated task v1 final report structure before completing a job; retained raw results in `result.txt` on validation failure.
- `local_harness_test.go`: Added focused tool, path, report, job-status, and raw-result tests using a fake Ollama HTTP server.
- `README.md` and `docs/OLLAMA-HARNESS.md`: Documented gates, compatibility, and limits.
- `VERSION`: Prepared `0.42.0` for the coordinator's feature commit.

## Checks

| Command | Result |
| --- | --- |
| `gofmt -l .` | Pass; no output |
| `go test ./...` | Pass |
| `go vet ./...` | Pass; no output |
| `git diff --check` | Pass; no output |

## Open items

- No real Carl process or model was run, per task constraint. The gates were verified with unit tests and a fake Ollama server.
- Per-call path resolution cannot prevent a concurrent filesystem change between validation and file open; the existing post-job worktree audit remains necessary.
- Ownership patterns are deliberately not expanded. Jobs that need writes must list exact document paths.

## Artifacts

- This report and the owned source, test, documentation, and version changes in the current worktree. No commit was created.
