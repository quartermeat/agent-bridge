Role: coding worker.

Historical task: superseded before completion because another coordinator advanced `main` to v0.45.1. Do not execute this task again.

Goal: prepare the canonical VERSION file for a documentation-only patch release after v0.44.0.

Owned paths: `VERSION` and your report document only, in your isolated worktree. Avoid all other source, configuration, data, and user files. Confirm `main` is still at v0.44.0 and annotated tag `v0.44.0` points to it; if it advanced, stop and report the current version rather than guessing. Change `VERSION` to `0.44.1` followed by one newline. Do not commit or tag.

Checks: `cat VERSION`, `git diff --check`, `git diff -- VERSION`, `git status --short`.

Write report to `docs/tasks/carl-v0441-doc-version-report-2026-11-30.md` in your worktree. Final message, 50 words or fewer, exactly:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
