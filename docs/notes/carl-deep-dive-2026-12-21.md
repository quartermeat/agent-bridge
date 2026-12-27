# Carl deep dive — 2026-12-21

> **Historical draft.** Observations from a development checkout before v1.2.0. See [handoff](../HANDOFF.md) for subsequent fixes.

## What Carl is

- A Go binary built from Agent Bridge with an interactive model harness.
- Modes: interactive EPM (needs fresh sudo auth at startup), `-worker` one-shot text, bridge jobs (`agent-bridge start --agent carl`), and subcommands `audit`, `perf`, `attention`, `desktop`, `gui`, `system-check`.
- Tools: read/list/grep/write/edit files, `run_command` (unsandboxed host shell, 30 s, 16 KiB), `request_admin_command` (sudo handoff, interactive only), `spawn_agent`, job inspection, timers.
- Telemetry: `~/.local/state/agent-bridge/carl/{turns,events,audit,attention,timers}.jsonl`. Docs: `docs/OLLAMA-HARNESS.md`, `docs/CARL-*.md`.

## Findings (worst first)

1. **The working tree doesn't build.** The uncommitted rewrite of `inference_scheduler.go` (+65/−263) and the untracked `models.go` (both Dec 19 ~17:35) both declare `modelSession`. They also delete the symbols that `localmodel.go` and `local_harness.go` use (`inferenceWaiter`, `idleInferenceGate`, `acquireInference`, …). The style looks like local-model output: `json:-` is an invalid tag, and `~/.ollama/config.json` is a hardcoded path. The untracked `watchdog.sh`, `docs/WATCHDOG.md`, `docs/DEPLOYMENT.md` and `docs/test-task.*` come from the same session. The installed binary can't have been built from this tree, so where it came from is unknown.
2. **The launcher default model isn't installed.** `localmodel.go:45` defaults to `qwen3-coder:30b`, and the launcher unit sets no override. `ollama list` shows only `qwen3.5:9b`, `qwen2.5-coder:14b` and `qwen3.8:27b`. Launch verdicts that rely on the default may fail.
3. **Reliability.** Of the last 100 turns, 31 failed with `model_failure`, and 10 had tool failures. Several failed in about 4–14 ms with 0 tokens, which looks like a missing or unloaded model. Turn p50 is 6.9 s, p95 is 102 s, and the max is 1.9 h. GPU wait is negligible.
4. **Model routing.** A model on a second local Ollama server required explicit host selection.
5. **The model docs disagree:**
   - Home `AGENTS.md`: worker = `qwen2.5-coder:14b`.
   - `packaging/profiles.yaml`: quick/std/epm all `qwen3.5:9b` (commit 288c0c8).
   - README line 66: "Qwen3.6 27B / 32k" (stale).
6. **Versioning rule broken.** Commit 288c0c8 has no `vX.Y.Z:` prefix and no tag. The latest tag is v1.1.0.

## Healthy

`carl system-check`: ok (monitor, Ollama, GPU 21.8 GB free, RAM 26 GB). Scheduler waits are ~0 ms. The sudo handoff, secret redaction and payload-free logs are well documented.

## Suggested order

1. Decide what to do with the broken uncommitted files: stash them to a branch, or discard them.
2. Point the launcher default and the docs at one installed model.
3. Fix the 288c0c8 versioning.
4. Investigate the fast `model_failure`s.
