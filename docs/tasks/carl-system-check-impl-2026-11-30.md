Role: coding worker.

Goal: implement Carl's deterministic hourly systems check command and a schedule v1 file using the existing approval-gated scheduler.

Context: `docs/tasks/carl-hourly-system-check-2026-11-30.md` is the requirement. Read `schedule.go`, `main.go`, the monitor's latest snapshot code, and existing JSONL logging conventions. Carl's interactive request failed with CUDA OOM; the check itself must never invoke Ollama model inference or consume GPU memory. A separate worker is modifying `local_harness.go`, `local_harness_test.go`, `README.md`, and `docs/OLLAMA-HARNESS.md`; do not edit those paths.

Owned paths: `main.go`, new `systemcheck.go`, new `systemcheck_test.go`, new `docs/CARL-SYSTEM-CHECK.md`, new `packaging/carl-system-check.yaml`, and `docs/tasks/carl-system-check-impl-report-2026-11-30.md`. Avoid all other source, config, state, services, and version files. Do not install, schedule, approve, commit, tag, or restart any process.

Acceptance:

1. `carl system-check` runs deterministic host checks without a model. It prints one JSON object and appends one private payload-free JSONL record under `~/.local/state/agent-bridge/carl/`. `carl system-check --latest` reads the newest record without running checks. Errors are visible in the JSON and a degraded run exits nonzero. Put bounded timeouts on network/process probes.
2. Include bridge monitor freshness, Ollama HTTP availability without model inference, NVIDIA VRAM usage/free when available, system available memory, and home filesystem free space. Missing optional NVIDIA tools produce `unavailable`, not a crash. Use stable fields and explicit threshold semantics; avoid dumping paths, environment, process arguments, prompts, or secrets into the log.
3. Provide a valid `schedule: v1` script YAML using the installed Carl binary, `on_calendar: hourly`, and a bounded timeout. It must work with `agent-bridge schedule add` and its existing approval flow. Do not bypass approvals.
4. Add meaningful tests using temporary state and fake probes/HTTP, including failures and latest readback. Document commands, log schema, on-the-hour timing, approval/rollback, and that the check is model-free.

Checks: `gofmt -l .`, `go test ./...`, `go vet ./...`, `git diff --check`, `git status --short`; validate schedule YAML through the repository parser test. Report commands/results, changed files, limitations, and artifacts. Do not edit `VERSION`; coordinator handles the release after integration.

Final message (50 words or fewer, exact YAML):

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```
