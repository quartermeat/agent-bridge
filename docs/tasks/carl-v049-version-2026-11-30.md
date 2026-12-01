Role: coding worker.

Goal: prepare the next minor VERSION for Carl's context cap and precise hourly schedule release.

Own only `VERSION` and `docs/tasks/carl-v049-version-report-2026-11-30.md` in your isolated worktree. Avoid all other files, services, installed binaries, commits, and tags. Confirm main and worktree HEAD both equal `eab74db` (`v0.48.0`) and annotated tag `v0.48.0` points there. If main advanced, stop and report the current version; do not guess. Otherwise set `VERSION` to `0.49.0` with one newline.

Checks: `cat VERSION`, `git diff --check`, `git diff -- VERSION`, `git status --short`. Write report with exact results. Final message exactly report v2 YAML, <=50 words; detail path is your report file. Do not commit or tag.

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
