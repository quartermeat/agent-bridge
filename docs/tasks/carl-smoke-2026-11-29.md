# Carl EPM worker smoke task

Role: EPM. This is a bounded live test of Carl as a document-writing worker. Work only in this isolated worktree. Read `VERSION` with Carl's file tool. Write `docs/tasks/carl-smoke-report-2026-11-29.md` containing the exact version you read, the file path, and one sentence describing why Carl can serve as an EPM document worker. Do not run commands, edit code, or touch other files. The worktree starts from v0.35.1; report what it actually contains.

Final response must be report v2 YAML with `status: done`, `checks: pass` if the file was read and report written, and `detail: /home/quartermeat/worktrees/agent-bridge-carl-smoke/docs/tasks/carl-smoke-report-2026-11-29.md`. Keep it under 50 words.
