Role: coding worker.

Goal: make the approved Carl hourly system check fire close to second 00 instead of systemd's default one-minute coalescing window.

Evidence: first run at 19:00:11 EST completed `ok`; `systemctl --user show agent-bridge-schedule-carl-system-check.timer -p AccuracyUSec` reported `1min`, and `OnCalendar=hourly` resolved to 19:00:00. The owner requested a check “once an hour on the hour.” The existing scheduler generates units in `schedule.go`.

Own `schedule.go`, `schedule_test.go`, `packaging/carl-system-check.yaml`, `docs/REFERENCE.md`, `docs/CARL-SYSTEM-CHECK.md`, and `docs/tasks/carl-hourly-accuracy-report-2026-11-30.md`. Avoid other source/docs, VERSION, installed units/binaries, running jobs/game/Ollama, commits, tags. A separate context-cap worker owns `local_harness.go`, `local_harness_test.go`, and `docs/OLLAMA-HARNESS.md`; do not edit them.

Add an optional positive `accuracy` duration field to schedule v1 YAML. Preserve existing schedules' default behavior when omitted. Validate it, write `AccuracySec=` only when present, and set `accuracy: 1s` in Carl's schedule. Add focused parser/unit tests for 1s, omission, and invalid values. Document that systemd still may start a little late due to load, and that the installed schedule entry requires an approval-gated remove/add to pick up the new setting. Do not perform that activation in this job.

Checks: `gofmt -l .`, focused `go test`, `go vet ./...`, full `go test ./...` if sandbox permits, `git diff --check`, `git status --short`. Report all results and any sandbox limits in your report. Final message exact report v2 YAML, <=50 words.

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
