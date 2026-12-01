# Carl context-cap fallback report

Status: implementation complete in this worktree; host verification remains open.

## Changed files

- `local_harness.go`: default context cap is 32,768; added validated `--context-limit` (1,024–262,144), session override state, and interactive `/context N|auto` with effective-cap display. Model-native limits still apply. Numeric overrides survive `/model`; auto re-evaluates the new model. Existing `/model` conversation clearing remains.
- `local_harness_test.go`: fake Ollama requests verify default, override, native model cap, model switch, auto, and validation; CLI invalid values are tested.
- `docs/OLLAMA-HARNESS.md`: documents limits, commands, and GPU-headroom caveat.

## Checks

- `gofmt -l .`: pass (no output).
- `GOCACHE=/tmp/agent-bridge-context-go-cache go test ./... -run 'TestHarnessContextCapsAndSwitch|TestHarnessContextLimitValidation' -count=1`: pass.
- `GOCACHE=/tmp/agent-bridge-context-go-cache go vet ./...`: pass.
- `git diff --check`: pass.
- `git status --short`: only the three implementation files and this report modified.
- `GOCACHE=/tmp/agent-bridge-context-go-cache go test ./... -timeout 30s`: failed in sandbox. `TestWatchTurnAutoResumes` cannot create a Unix socket (`setsockopt: operation not permitted`); `TestDeathRecoveryFlow` then timed out in an unrelated game mailbox path. Coordinator should rerun the full suite on the host.

## Open items and risks

- Host full-suite verification is required. No live GPU or Ollama state was changed or tested.
- A lower default can improve memory headroom, but does not guarantee coexistence with another model or game.
