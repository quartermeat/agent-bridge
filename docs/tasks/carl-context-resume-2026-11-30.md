# Carl context continuation

Role: coding worker. Fresh job continuing halted Codex job `20261129T212358-2538182`. The bridge recorded `halt.kind: usage_limit`, `code: usage_limit_exceeded`; its event log ends with a usage-limit error at `/home/quartermeat/.local/state/agent-bridge/jobs/20261129T212358-2538182/events.jsonl`. Preserve its partial work, already applied and staged in this new isolated worktree. Do not commit, install, restart Carl, or copy private archive contents into the repo.

The base is now `main` v0.40.0 after unrelated concurrent commits. The staged change adds only interactive Carl loading of the two private handoff files, tests, and docs. The original worker had prepared v0.38.0 but that version is obsolete. Own `VERSION`, `local_harness.go`, `local_harness_test.go`, `README.md`, `docs/OLLAMA-HARNESS.md`, and `docs/tasks/carl-context-resume-report-2026-11-30.md`. Avoid other files, including the staged install task/report and original task docs. Prepare `VERSION` as 0.41.0 for a feature commit.

Review the staged patch against `docs/tasks/carl-knowledge-2026-11-29.md` and `docs/tasks/carl-context-2026-11-29.md`. Ensure only interactive non-prompt-file sessions receive the archive; jobs and prompt-file runs receive none. Missing/oversized/unreadable files must not break Carl. Keep contents out of logs and repository output. Tests use fixtures only. Run `gofmt -l .`, `go test ./...`, `go vet ./...`, `git diff --check`, and `git diff --cached --check`. Fix concrete bugs within owned paths. Write exact results/open items to the report file.

Final response is exactly report v2 YAML under 50 words, no fence or prose, with detail path `/home/quartermeat/worktrees/agent-bridge-carl-context-resume/docs/tasks/carl-context-resume-report-2026-11-30.md`.
