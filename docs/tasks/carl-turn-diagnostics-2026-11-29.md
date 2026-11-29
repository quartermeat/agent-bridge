# Carl turn diagnostics

## Task

Add private, durable metrics for every Carl turn so the coordinator can compare behavior across interactive and bridge-job sessions. Preserve the existing full tool audit and live monitor. Never record prompt, response, thinking, tool argument or result text in the metrics log. Keep the running Carl process intact during development.

## Result

The Codex coding worker in `worker/carl-diagnostics` added `carl/turns.jsonl`, per-turn token and request counts, elapsed time, outcome and error category, private permissions, and tests. It updated the local harness documentation and prepared version 0.33.1. The worker ran `gofmt -l .`, `go test ./...`, `go vet ./...`, and `git diff --check` successfully. The coordinator repeated Go tests, vet, formatting, and diff checks on the integration tree.

Bridge job: `20261129T201932-2211312`. The running Carl binary predates this change; metrics start when an updated binary is launched.

## Next task

Add payload-free lifecycle events and a report command that aggregates turn metrics and events by session, including sessions started by users and bridge jobs. Make the report useful for assessing Carl as an EPM worker. Verify a live separate Carl session after installing the updated binary.
