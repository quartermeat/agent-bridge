# Carl systems check implementation report

## Changed files

- `main.go`: routes `carl system-check` before interactive harness startup.
- `systemcheck.go`: bounded, deterministic probes; result aggregation; private JSONL append and latest readback.
- `systemcheck_test.go`: aggregation, degraded and unavailable behavior, latest readback, monitor freshness, fake HTTP, malformed records, and schedule parser validation.
- `packaging/carl-system-check.yaml`: hourly v1 script entry with 30-second timeout.
- `docs/CARL-SYSTEM-CHECK.md`: commands, schema, thresholds, timing, approval, and rollback.
- This report.

## Checks

- `gofmt -l .`: pass, no output.
- `GOCACHE=/tmp/carl-system-check-go-cache go test ./... -run '^TestSystemCheck' -count=1`: pass.
- `GOCACHE=/tmp/carl-system-check-go-cache go vet ./...`: pass, no output.
- `git diff --check`: pass, no output.
- `GOCACHE=/tmp/carl-system-check-go-cache go build -o /tmp/carl-system-check-worker .`: pass.
- `GOCACHE=/tmp/carl-system-check-go-cache go test ./...`: fail in unrelated existing tests because this sandbox blocks local sockets (`TestWatchTurnAutoResumes`, `TestExplorerRepliesDuringRoutineAndPauseInterrupts`, `TestInputGuardTriggerAndResume`, and `TestHarnessToolLoopAndLimits`). The package panics when its existing `httptest.NewServer` tries to listen. This needs a run in an environment that permits local sockets.

A temporary `carl` binary run with an isolated `/tmp` state directory printed one degraded JSON object and exited 1. A subsequent `--latest` printed the same object and exited 0. The isolated environment lacked a monitor snapshot and reachable Ollama HTTP endpoint; the NVIDIA query failed and was reported unavailable. This is not a live installed-timer test.

## Open items

The coordinator must rerun the full suite where local sockets are permitted, review, integrate, install a matching binary, run a live check, queue and approve the schedule, verify generated service/timer syntax and next trigger, and observe a scheduled run. No schedule, service, installed binary, approval, or commit was changed here.
