# Carl v0.48.0 and Hourly System‑Check Report

This report summarizes the Carl v0.48.0 release and the new deterministic hourly systems check. The release bump was documented in the version-preparation report. The separate host activation report verifies that the timer was enabled.

## Carl v0.48.0 Release

The `VERSION` file was updated from `0.47.0` to `0.48.0`, and a corresponding version‑preparation report was generated.  The report lists all relevant checks that passed:
- `cat VERSION` returned `0.48.0`
- `git diff --check` produced no output
- `git diff -- VERSION` shows the expected line change
- `git status --short` indicates the `VERSION` file was modified and the report added

These checks confirm the version bump was applied cleanly without affecting other files.  The report is located in `docs/tasks/carl-v048-version-report-2026-11-30.md`.

## Hourly Systems Check

Carl now includes a deterministic, model‑free system check that runs hourly via a systemd user timer.  The schedule is defined in `packaging/carl-system-check.yaml`:

```yaml
schedule: v1
id: carl-system-check
kind: script
command:
  - /home/quartermeat/.local/bin/carl
  - system-check
cwd: /home/quartermeat
on_calendar: hourly
timeout: 30s
description: Deterministic hourly Carl systems check
```

Key points:
- **Script**: Executes `carl system-check` from the user's bin directory.
- **Frequency**: `on_calendar: hourly` triggers at the start of every hour.
- **Timeout**: `30s` ensures the check completes quickly.
- **Deterministic**: The check logs JSONL entries of GPU, memory, disk, and Ollama HTTP status without invoking model inference.

The schedule file is included in the repository. The host activation worker approved its exact pending request and verified the timer is enabled. Its first automatic run was still pending when that report was written.

## Summary

Carl v0.48.0 adds a model-free hourly systems check with a 30-second timeout. The manual check passed; the first scheduled run still needs verification.

---

**Citations**
- [Carl v0.48.0 version report](../tasks/carl-v048-version-report-2026-11-30.md)
- [Hourly systems-check schedule](../../packaging/carl-system-check.yaml)
- [Host activation report](carl-v048-host-report-2026-11-30.md)
