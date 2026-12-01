# Carl hourly accuracy implementation report

Status: done.

Changed files:
- `schedule.go`: added optional positive `accuracy` duration to the schedule v1 parser and JSON entry; emits `AccuracySec=` only when supplied.
- `schedule_test.go`: covers one-second accuracy, omitted accuracy, and invalid values in parser and generated timer units.
- `packaging/carl-system-check.yaml`: sets `accuracy: 1s`.
- `docs/REFERENCE.md` and `docs/CARL-SYSTEM-CHECK.md`: document accuracy, possible load-related delay, and the approval-gated remove/add needed to update an existing installed schedule.

Checks:
- `gofmt -l .`: pass (no output).
- `go test ./... -run 'TestScheduleAccuracy|TestScheduleStrictYAML|TestScheduleRegistry'`: pass.
- `go vet ./...`: pass.
- `go test ./...`: pass (135.304s).
- `git diff --check`: pass.
- `git status --short`: only the six owned files changed, including this report.

Open: Existing installed Carl timer has not been changed. Applying the new accuracy requires the approval-gated removal and re-addition described in the documentation.
