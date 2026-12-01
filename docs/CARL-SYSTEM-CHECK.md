# Carl systems check

`carl system-check` is a deterministic host check. It does not call Ollama inference endpoints, load a model, or need GPU memory. It prints one JSON object, appends the same payload-free result to `~/.local/state/agent-bridge/carl/system-check.jsonl`, and returns nonzero when degraded. `carl system-check --latest` reads the newest stored record without probing or writing. The state root follows `AGENT_BRIDGE_STATE_DIR` when set.

The v1 JSON object contains `version`, UTC `time`, `result` (`ok` or `degraded`), and `monitor`, `ollama`, `gpu`, `memory`, `home_disk` objects. Each probe has `status` (`ok`, `degraded`, or optional GPU `unavailable`) and an optional fixed `reason` code. Measurements are `age_seconds`, `available_mib`, `free_mib`, `used_mib`, and `gpu_count` where relevant. No paths, commands, process arguments, prompts, environment values, HTTP body, or raw error text enter the log. Directory and file permissions are 0700 and 0600.

The monitor must have a valid `latest.json` snapshot sampled within 30 seconds; timestamps more than 5 seconds in the future fail. Ollama receives a bounded GET `/api/tags` request (default `http://127.0.0.1:11434`, or `OLLAMA_HOST`) and any 2xx response passes. The NVIDIA probe uses `nvidia-smi` with a 3-second process timeout. Its absence or failure is `unavailable` and does not degrade the overall result. On multiple GPUs, `used_mib` is the sum and `free_mib` is the minimum. System `MemAvailable` must be at least 1024 MiB; free space on the home filesystem must be at least 5120 MiB; minimum GPU free VRAM must be at least 1024 MiB when the probe succeeds. Equality passes. A degraded check exits 1. Probe failures use fixed reason codes. A log write failure also exits 1 and appears in the printed JSON.

## Schedule

`packaging/carl-system-check.yaml` is a `schedule: v1` script entry using `/home/quartermeat/.local/bin/carl system-check`, `on_calendar: hourly`, `accuracy: 1s`, and a 30-second timeout. `hourly` means the top of every hour in the user timer's local timezone. The one-second `AccuracySec` narrows systemd's timer coalescing window; system load can still make a run start a little late. The systemd user timer has `Persistent=true`, so a missed trigger can run after the timer starts. The bridge schedule runner records each invocation as a bridge job and captures stdout/stderr in that job's private stderr log. The timer service's failure is visible in the user journal; the result detail is in the JSONL record and bridge job log.

After installing the matching Carl binary, queue the schedule with `agent-bridge schedule add packaging/carl-system-check.yaml`. This creates a pending approval; inspect `agent-bridge approvals`, then use `agent-bridge approve REQUEST_ID` only after review. Confirm with `agent-bridge schedule show carl-system-check` and `systemctl --user list-timers agent-bridge-schedule-carl-system-check.timer` for its exact next trigger. Use `carl system-check --latest` for read-only status. To roll back, run `agent-bridge schedule remove carl-system-check`, inspect the new pending request, and approve that removal with `agent-bridge approve REQUEST_ID`. No timer is installed merely by checking in this file. An already installed Carl schedule keeps its existing timer setting until its removal and re-addition are approved through this same gate; updating the repository YAML alone does not change it.

## What interactive Carl sees

Run `carl attention` for the hourly host health, the current bridge sessions and jobs, and any incidents requiring attention. Interactive Carl receives a fresh copy when answering a question. Ask him which agent needs you or when the PC was last checked.

While waiting at the prompt, Carl checks the bridge every minute. He distinguishes a session ready for new work from one waiting for approval. He checks failed or halted jobs, refreshes stale monitor data, and rechecks a missing, stale, or degraded host sample. A queued job older than a day without a live worker warrants inspection before retrying it.

Carl prints the affected ID and next action in his terminal. New and cleared incidents are recorded in `~/.local/state/agent-bridge/carl/attention.jsonl`. Each interactive session tracks the incidents it has already reported. The idle checks use no model tokens. Human approval stays in the session or approval queue where the request originated.

See the [session supervision verification](tasks/carl-session-attention-2026-11-30.md) for the original behavior and checks.
