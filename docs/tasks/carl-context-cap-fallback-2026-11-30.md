Role: coding worker.

Goal: finish the context-cap feature after Carl coder job `20261130T235807-3553852` failed with Ollama HTTP 500 malformed tool-call JSON.

Read the original requirement `docs/tasks/carl-context-cap-2026-11-30.md`. The failed Carl job's preserved partial worktree is `/home/quartermeat/worktrees/agent-bridge-carl-context-cap`; its only diff changes `harnessContextLimit` from 65536 to 32768. Reuse that one-line edit if appropriate, then implement the rest in your fresh isolated worktree. Do not merge or delete the failed worktree. The bridge result and `carl perf` record 162,667 input/3,536 output tokens, 17 model requests, and a model HTTP parsing error; no files beyond `local_harness.go` changed.

Own `local_harness.go`, `local_harness_test.go`, `docs/OLLAMA-HARNESS.md`, and `docs/tasks/carl-context-cap-fallback-report-2026-11-30.md`. Avoid all other code, docs, version files, services, installed binaries, game/Ollama state, commits, tags. Implement the requirement with a 32,768 default, bounded `--context-limit N` for interactive/prompt-file launches, and interactive `/context N|auto` that persists across model switches. Add meaningful fake Ollama/CLI tests. Keep Carl's conversation unless existing `/model` behavior clears it.

Checks: `gofmt -l .`, `go test ./...`, `go vet ./...`, `git diff --check`, `git status --short`. If sandboxed loopback tests fail, run focused tests and report exact failures for coordinator host rerun. Do not commit. Final message exact report v2 YAML, <=50 words, with detail path to your report file.

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
