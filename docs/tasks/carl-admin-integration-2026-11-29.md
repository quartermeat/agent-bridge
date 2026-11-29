# Carl admin handoff integration task

Role: coding worker. Fresh job in this isolated integration worktree; do not commit or install binaries.

The coordinator applied the reviewed `worker/carl-admin` patch onto `main` v0.36.0 after another coordinator advanced the repository. The original worker had prepared v0.36.0 from an older base, so this job must prepare `VERSION` as `0.37.0`. The existing code and docs are staged; preserve them and make only scoped corrections.

Own `VERSION`, `local_harness.go`, `local_harness_test.go`, and `docs/tasks/carl-admin-integration-report-2026-11-29.md`. Avoid all other files. Verify the combined diff against v0.36.0 and the administrator handoff requirements in `docs/tasks/carl-admin-handoff-2026-11-29.md`. Pay special attention to controlling-terminal foreground handoff, `sudo -k`, cancellation, scanner pause, prompt-file/job refusal, and absence of password or privileged output in model/log data. Use fake sudo only; do not invoke real sudo or restart Carl. Fix any concrete implementation flaw within owned paths and document it. Run `gofmt -l .`, `go test ./...`, `go vet ./...`, and `git diff --check` (include staged diff check). Report exact results and open risks in `docs/tasks/carl-admin-integration-report-2026-11-29.md`.

Final message must be exactly this YAML under 50 words, no code fence or prose:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /home/quartermeat/worktrees/agent-bridge-carl-admin-int/docs/tasks/carl-admin-integration-report-2026-11-29.md
```
