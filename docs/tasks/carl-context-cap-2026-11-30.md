Role: coding worker.

Goal: reduce Carl's default Ollama context from 65,536 to 32,768 tokens and add an explicit bounded override for users who need more context.

Evidence: with StarRupture and only `gpt-oss:20b` loaded on the RTX 3090 Ti, `ollama ps` showed Carl's gpt session using a 65,536 context while NVIDIA reported only 1.4 GiB free. Gemma4 previously returned CUDA OOM when it tried to load beside the game and pinned gpt. The owner wants the game running continuously and prefers gpt's faster responses. The default reduction should improve headroom; it is not a guarantee against OOM.

Own `local_harness.go`, `local_harness_test.go`, `docs/OLLAMA-HARNESS.md`, and `docs/tasks/carl-context-cap-report-2026-11-30.md` in your isolated worktree. Avoid other source/docs, services, installed binaries, game state, Ollama state, commits, tags, and VERSION. Do not install or restart anything.

Acceptance:

1. Default Carl model requests use at most 32,768 `num_ctx`, while respecting a smaller model-native limit.
2. Add `--context-limit N` for `carl` and `agent-bridge local` launches, with an explicit safe range, clear usage errors, and documentation. It must work for interactive and prompt-file sessions. An explicit limit should persist through interactive `/model` changes; auto/default should re-evaluate the new model.
3. Add `/context N` and `/context auto` for interactive Carl so an owner can change the cap in the current session without a restart. Show the effective cap, and keep the chosen cap across subsequent turns. Do not clear conversation unless already required by `/model` semantics.
4. Add focused tests of request `num_ctx`, invalid limits, model switch, and interactive commands using the existing fake Ollama test patterns. Avoid requiring live GPU/model access. Run relevant tests, `gofmt -l .`, `go vet ./...`, `git diff --check`; run full `go test ./...` if the sandbox permits local sockets, otherwise report the limit for host verification.

Write a report with changed files, checks/results, risks, and artifacts. Final message exactly report v2 YAML, <=50 words. Do not delegate your assigned task:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
