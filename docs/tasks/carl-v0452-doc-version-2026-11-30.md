Role: coding worker.

Goal: prepare the canonical `VERSION` file for a documentation-only patch release after v0.45.1.

Owned paths: `VERSION` and `docs/tasks/carl-v0452-doc-version-report-2026-11-30.md` in your isolated worktree. Avoid all other edits, commits, tags, and process changes. Confirm worktree HEAD is `bbe9c69` (`v0.45.1`), `main` is still at that commit, and tag `v0.45.1` points there. If `main` has advanced, stop and report; do not guess the next version. Change `VERSION` from `0.45.1` to `0.45.2` with one newline. Do not commit or tag.

Checks: `cat VERSION`, `git diff --check`, `git diff -- VERSION`, `git status --short`.

Write report to the owned report document. Final message, 50 words or fewer, exactly:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
