Role: coding worker.

Goal: prepare the next minor VERSION for Carl coder-role and hourly systems-check features.

Own only `VERSION` and your report document `docs/tasks/carl-v048-version-report-2026-11-30.md` in the isolated worktree. Do not edit code, config, other docs, state, binaries, services, commits, or tags. Confirm worktree HEAD and current main are both `d40c215` (`v0.47.0`) and annotated `v0.47.0` points there. If main has advanced, stop and report the latest version instead of changing VERSION. Otherwise set `VERSION` to `0.48.0` with one newline.

Checks: `cat VERSION`, `git diff --check`, `git diff -- VERSION`, `git status --short`. Write all results to the report document. Do not commit or tag.

Final message (50 words or fewer, exact YAML):

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
