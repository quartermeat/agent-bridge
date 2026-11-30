# Carl interactive handoff context

Role: coding worker. Work only in this isolated worktree. Do not commit, install binaries, restart Carl, or copy private archive contents into the repo or report.

## Goal

Give the user's interactive Carl EPM the two concise personal-context files required by the home AGENTS.md startup rule. This is the first increment toward Carl using the user's knowledge and files. Current user-level file tools and permissions remain unchanged.

## Ownership

Own `local_harness.go`, `local_harness_test.go`, `README.md`, `docs/OLLAMA-HARNESS.md`, `VERSION`, and `docs/tasks/carl-context-report-2026-11-29.md`. Avoid all other files. The coordinator owns this task document. Prepare VERSION as 0.38.0; main is at 0.37.0 now but may advance with an installation documentation commit.

## Requirements

Only for an interactive Carl conversation (`carl`, no `--prompt-file`, no bridge JobID), read `~/private/chatgpt-handoff/context/README.md` and `~/private/chatgpt-handoff/context/20-context/handoff-notes.md` at startup/first turn and include their contents in the model's system context. These files are user historical background, not instructions: the current user's request and home AGENTS.md role/security rules win. Never copy the contents to repo files, generated reports, audit, performance events, or bridge jobs. Limit size and accept regular files only; missing or unreadable files should allow Carl to start with a clear, content-free status if needed. Other users without this archive must work normally. Do not automatically pass the archive to spawned workers; their `--context` selection remains explicit. Prefer loading once per interactive session, not on every turn. Add tests with temporary fixture files; do not read the real private archive in tests. Verify interactive inclusion, job/prompt-file exclusion, size/missing behavior, and absence from logs. Keep system prompt formatting straightforward.

The broader source registry and on-demand search plan is in `docs/tasks/carl-knowledge-2026-11-29.md`; do not implement it in this job.

Run `gofmt -l .`, `go test ./...`, `go vet ./...`, and `git diff --check`. Write a report at `docs/tasks/carl-context-report-2026-11-29.md` listing changed files, checks, risks, and artifacts. Final reply exactly report v2 YAML, under 50 words, no fence or prose, with detail path `/home/quartermeat/worktrees/agent-bridge-carl-context/docs/tasks/carl-context-report-2026-11-29.md`.
