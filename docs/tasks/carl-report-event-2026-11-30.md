# Carl report-repair event follow-up

Role: coding worker. Fresh job in isolated integration worktree; do not commit or install binaries.

The coordinator staged a reviewed v0.43.0 report-repair patch. Review found one concrete gap: `turn()` emits `harnessEvent{Event: "report_repair"}`, but `buildCarlPerf` rejects that event name, so `carl perf` reports a skipped log line and cannot count repairs. Fix this within the owned paths while preserving the staged feature.

Own `local_harness.go`, `local_harness_test.go`, `docs/OLLAMA-HARNESS.md` if a schema note is needed, and `docs/tasks/carl-report-event-report-2026-11-30.md`. Avoid all other files, including VERSION (already prepared as 0.43.0). Accept `report_repair` as a fixed payload-free event in `carl perf`; expose a `report_repairs` count in aggregate and session stats. Add a focused test that emits/reads such an event and verifies `skipped_lines: 0`, a count of one, and no payload text. Ensure one bounded retry still works and tests pass. Run `gofmt -l .`, `go test ./...`, `go vet ./...`, `git diff --check`, and `git diff --cached --check`. Report exact checks and open items in the report file.

Final message exactly report v2 YAML under 50 words, no fence/prose, detail `/home/quartermeat/worktrees/agent-bridge-carl-report-int/docs/tasks/carl-report-event-report-2026-11-30.md`.
