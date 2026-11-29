# Carl performance and event logging task

Role: coding worker (Claude usage-limit fallback)

This is a fresh job resuming halted Codex job `20261129T202515-2246806`. The bridge recorded `halt.kind: usage_limit`, `code: usage_limit_exceeded`, and the event log ends with a usage-limit error. That worktree has only these task documents and no code changes to carry forward. The preserved evidence is `/home/quartermeat/.local/state/agent-bridge/jobs/20261129T202515-2246806/events.jsonl`.

## Goal

Make Carl's interactive EPM and bridge-job sessions observable through one private, payload-free performance and event log, regardless of who started them. Add a concise CLI report that the coordinator can use to assess Carl as an EPM worker.

## Ownership

Own `local_harness.go`, `local_harness_test.go`, `main.go`, `main_test.go`, `README.md`, `docs/OLLAMA-HARNESS.md`, and `VERSION`. This task file belongs to the coordinator; do not edit it. Avoid all other files. Do not commit, install a binary, restart Carl, or touch its current session. Preserve unrelated changes.

## Context

Version 0.33.1 has `carl/turns.jsonl`: one summary per turn. The existing `carl/audit.jsonl` includes full tool arguments/outcomes and must remain unchanged. Bridge jobs have their own payload-bearing event log. The live monitor gives recent state, but no durable lifecycle history. Carl's code currently lives in `agent-bridge`; a dedicated Carl repo is a future release plan. The user will keep an interactive Carl EPM up and wants coordinator access to assess it alongside spawned Carl workers.

## Implementation

Add `~/.local/state/agent-bridge/carl/events.jsonl`, private directory mode 0700 and file mode 0600. Record fixed event types and schema: turn start/end; each model request start/end with elapsed time, token usage and outcome; each tool start/end with safe tool name, elapsed time and outcome; and relevant cancellation/error/loop-limit outcome. Correlate events with the existing session IDs and a per-turn ID. Do not record prompt, response, thinking, tool argument/result, path target, raw error string, or any other user content. Ensure concurrent sessions cannot interleave or corrupt JSONL entries. Surface logging failures without causing successful turns to fail. Avoid excessive disk writes or latency; document the tradeoff. Both interactive `carl` and `agent-bridge start --agent carl` must use this instrumentation by virtue of the shared harness.

Add `carl perf` (or `carl diagnostics`, choose one) with optional bounded recent-turn count and session filter. It should read the private summaries and events and print compact, machine-readable JSON containing per-session/aggregate turn outcomes, timing, token usage, model request counts, tool counts by name, tool errors, and perhaps latency percentiles. Default output must never include content from the existing audit. Handle missing/partial logs clearly. Update help/docs with exact usage and examples. Prepare version 0.35.0 as the canonical version file; another coordinator advanced main to 0.34.0 with unrelated files.

## Acceptance and checks

Focused tests: event ordering and correlation for success, tool call, model failure, cancellation, loop limit; safe fields with secret sentinel absent; valid JSONL and permissions under concurrent writes; perf aggregation/filtering and missing logs. Run `gofmt -l .`, `go test ./...`, `go vet ./...`, and `git diff --check`. The coordinator will perform an end-to-end live test later. Report checks and remaining limits in `docs/tasks/carl-observability-report-2026-11-29.md` in this worktree.

## Report spec (v2)

Final reply is exactly this YAML, 50 words or fewer, no surrounding prose:

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /home/quartermeat/worktrees/agent-bridge-carl-observability-fallback/docs/tasks/carl-observability-report-2026-11-29.md
```

The report file lists changed files, each check/result, open items, and artifacts.
