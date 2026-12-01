Role: coding worker

Goal: Prepare the Carl project patch version for its Steinberger watchdog recovery documentation.

Own: `VERSION` only, plus your report file in isolated worktree. Avoid all other paths. Base on current main `v0.50.0`; change VERSION to `0.50.1`. Do not commit or tag. Check `git diff --check`, old/new version, and working-tree scope. Report exact results and open items to `docs/tasks/steinberger-doc-version-report-2026-11-30.md` in worktree.

Final reply exactly:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
