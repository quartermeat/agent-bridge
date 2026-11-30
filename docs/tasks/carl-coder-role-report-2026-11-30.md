# Carl coder role report — 2026-11-30

Status: done. No commit or tag was made.

## Changed files

- `local_harness.go`: added a coder-specific first system message for explicitly assigned coder bridge jobs; filtered coder delegation tools and bridge-job administrative handoff from Ollama schemas; denied coder delegation calls before side effects.
- `local_harness_test.go`: expanded fake Ollama schema/system-message coverage across coder, EPM, and interactive roles; added direct runtime denial checks. Existing task v1 report and EPM command tests remain in the full suite.
- `README.md`, `docs/OLLAMA-HARNESS.md`: documented role-specific prompts, schemas, and runtime limits.
- `VERSION`: unchanged in this worktree. Main advanced from `0.46.0` to `0.47.0` during the job, so the base condition for preparing a version edit no longer holds.
- This report.

## Checks

- `gofmt -l .`: pass; no output.
- `go test ./...`: pass; `ok agent-bridge 135.021s` on the final run. An earlier full run also passed in 136.919s.
- `go vet ./...`: pass; no output.
- `git diff --check`: pass; no output.
- `git status --short`: only the five owned implementation, documentation, and report files are changed or added; `VERSION` matches the worktree base.
- `go test -run '^TestHarnessCoderRejectsDelegationCalls$' -count=1 .`: pass.

## Open items

- Main is now `0.47.0` (`d40c215`); integration should choose the next minor version against the then-current main (currently `0.48.0`). No version edit was retained because the base changed. A separate focused fake Ollama test invocation failed to open a loopback listener under the sandbox; the complete `go test ./...` run passed twice, including that test. Installed binaries and running Carl processes were not changed.

## Artifacts

- Worktree diff in five owned files; no commit or tag.
