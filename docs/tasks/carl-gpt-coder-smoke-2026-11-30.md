Role: coding worker.

Goal: demonstrate a bounded Carl coder job using the already loaded `gpt-oss:20b` model.

Own only `docs/tasks/carl-gpt-coder-smoke-output-2026-11-30.md` and the same file as your report detail. Avoid code edits, commands that change state, delegation, admin actions, secrets, and other files. Read `VERSION` and `docs/CARL-SYSTEM-CHECK.md`. Write a brief report stating the version, the model-free check command, the scheduled interval, and the source path for each claim. Run only read-only checks if helpful. Return the exact report v2 YAML with the report file's absolute path. Do not commit.

Final format, at most 50 words:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
