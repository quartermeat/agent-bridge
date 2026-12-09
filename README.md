# agent-bridge

One local interface for coordinating AI agents: Codex jobs, Grok and Ollama prompts, live Claude/Codex activity, token usage, and GPU VRAM. Full details: [docs/REFERENCE.md](docs/REFERENCE.md).

## Communication rule

Every message sent through agent-bridge is a YAML document of **50 words or fewer**, with no prose around it. Anything longer goes in a file, linked by `detail:`. The specs live in `~/AGENTS.md` ("Response length"); change them only there, and bump the version key.

Task message (coordinator → worker, the job's prompt):

```yaml
task: v1
goal: one sentence
owns: [path, ...]
avoid: [path, ...]
checks: [command, ...]
detail: /absolute/path/to/task.md
```

Report message (worker → coordinator, its final message):

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```

The coordinator rejects messages that do not parse or exceed 50 words.

## Commands

```bash
agent-bridge start --cwd DIR --name NAME --prompt-file task.yaml [--agent codex|claude|ollama] [--role coder|epm] [--profile NAME] [--model M] [--fallback-for JOB_ID] [--write] [--spawned-by AGENT_ID] [--context PATH[,PATH...]] [--context-work]
agent-bridge local [--model MODEL] [--cwd DIR] [--yes] [--prompt-file F]
carl [--model MODEL] [--cwd DIR] [--yes] [--prompt-file F]
carl audit [--n 20]
agent-bridge ask [--provider grok|ollama] --model MODEL [--prompt-file F] [--name NAME]
agent-bridge ask --provider ollama --list-models
agent-bridge request --file launch.yaml | request-status REQUEST_ID
agent-bridge launcher [--once] | approvals | approve [--profile NAME] REQUEST_ID | deny REQUEST_ID
agent-bridge schedule add FILE | schedule list [--json] | schedule show ID | schedule remove ID | schedule run ID
agent-bridge list | show JOB_ID | wait JOB_ID... | stop JOB_ID | ack JOB_ID
agent-bridge snapshot | latest | watch [--interval 2s] [--plain] [--once]
agent-bridge speak --text 'Agent bridge is ready.'
agent-bridge voice --agent claude [--access read|work] --source PULSE_SOURCE --wake-word 'hey agent' [--max-utterance 30s] [--follow-up 20s]
agent-bridge voice-log [--follow] [--lines 50] [--json]
```

- `start` launches a Codex or Claude job in a user systemd unit. Codex jobs are `coder` and Claude jobs are `epm` (engineering project manager: documents, requirements, schedules, planning). The default agent is Codex; `--agent claude` defaults to role `epm` and profile `claude-epm`, while Codex defaults to role `coder` and profile `codex-std`. `--agent codex --role epm` is rejected. `--agent claude --role coder` is accepted only with `--fallback-for JOB_ID`, naming a Codex coder job that halted on a usage limit (`halt.kind == usage_limit`) while Claude has capacity; the job records `fallback_for`, defaults to `claude-std`, and inherits that job's `cwd` when `--cwd` is omitted. A launcher request may carry `fallback_for` too; the model verdict cannot add or drop it, and a coder request without it still waits as `queued_usage_limit`. Coder requests without `fallback_for` stay queued while Codex is exhausted. Read-only Claude jobs allow Read, Grep, and Glob. Claude EPM write jobs run in restricted mode and receive path-scoped `Edit(path)` permissions (which also govern Write) for `docs/**`, Markdown, README/HANDOFF, and task/report files, with no Bash. An EPM task envelope with `owns` containing a code path is rejected. Claude coder fallbacks retain the existing Go, Make, formatting, and Git Bash allowlist and receive a Tool rules prompt block. On completion, Claude EPM worktrees are audited with `git status --porcelain`; non-document changes set `status: violation`, list paths in `show`, and are logged in `decisions.jsonl`. L1 has no per-tool approval prompt. The measured local-model trial is in [local feedback](docs/LOCAL-FEEDBACK.md); the opt-in phone read worker is described below. Jobs expose `agent`, `role`, and `depth` in JSON and the live view.
- Worker prompts begin with a role block requiring one bare `report: v2` YAML document of at most 50 words. Inside a job, only the named read-only commands are allowed, plus `request` for an EPM and `local-model yield` as a command wrapper. This guard stops accidental recursion; it is not a security boundary. A process that detaches from its parent and clears its environment, or overrides `AGENT_BRIDGE_STATE_DIR`, is not detected. See [worker roles](docs/REFERENCE.md#worker-roles).
- `schedule add FILE` queues a `schedule: v1` entry for approval. `approvals` shows pending additions and removals; `approve REQUEST_ID` installs or removes a systemd user timer and service, while `deny REQUEST_ID` discards the request. `schedule list [--json]` and `schedule show ID` inspect installed entries. `schedule run ID` runs one approved script immediately, with its exit code and log recorded as a job visible through `list` and `show JOB_ID`. Entries live in `~/.local/state/agent-bridge/schedules/`. `local-epm` entries are recognized but refused with `local_epm_not_implemented`.
- `request` queues a `launch: v1` YAML file in a private spool and prints its ID. `request-status` returns queued, pending, approved (with job ID), rejected, denied, or failed. The default spool is `/tmp/agent-bridge-$UID/spool`; override with `AGENT_BRIDGE_SPOOL_DIR`. A coordinator may request only an `epm`; only a running Claude EPM may request a Codex `coder` or a sub-EPM. The `launcher` user service applies hard rules, asks Ollama for a launch verdict, and creates the worktree before starting the job. `approvals` lists escalations; `approve` and `deny` resolve one. The default model is `qwen3-coder:30b` (`AGENT_BRIDGE_LAUNCHER_MODEL`). The always-up unit is `packaging/agent-bridge-launcher.service`.
- Named profiles select model, effort, and wall clock limit. Coders use `codex-*` profiles and EPMs use `claude-epm` (or `claude-deep` with user approval); `claude-quick` and `claude-std` remain in the file but no role can use them. `packaging/profiles.yaml` is the default; `~/.config/agent-bridge/profiles.yaml` overrides it (`AGENT_BRIDGE_PROFILES` for tests). See [job profiles](docs/LAUNCHER-PROFILES.md). The viewer includes local Ollama completions and loaded models.
- `--context` passes selected files from the context root to a `start` job under the sharing policy; repeat it or separate paths with commas. Work-sensitive files require `--context-work`.
- `ask` sends one prompt to Grok (xAI API key required) or a local Ollama model and prints the reply. It cannot run tools.
- `local` starts Carl, a tool-using Ollama EPM chat, or runs one prompt with `--prompt-file`. Build the direct command with `go build -o ~/.local/bin/carl .`; `carl` accepts the same options. Without `--model`, it lists installed models and marks loaded models with `*`. `/model NAME`, `/models`, `/clear`, and `/exit` control the chat. On this owner's host, file tools can access any user-accessible path and `run_command` runs on the host as the user. Interactive writes and commands confirm through the terminal; `--yes` skips confirmation and appears in the banner. `carl audit` shows the private local tool-call log. This unsandboxed host access is intentional and carries prompt-injection risk. See [local harness](docs/OLLAMA-HARNESS.md).
- `start --agent ollama` launches Carl in the job registry and user systemd service. The default role is EPM; `--role coder` explicitly assigns coder. Jobs without `--write` refuse writes and commands; jobs with `--write` act without a terminal prompt. The Ollama service adds no sandbox restrictions. EPM violations are audited.
- `wait` blocks until jobs finish. Coordinators wait on every job they start.
- `ack` clears a halted job's alert after it has been resolved.
- `speak` reads `--text` or stdin, synthesizes stereo speech locally with FFmpeg's Flite filter, and plays it through the default PulseAudio/PipeWire sink with `paplay`. It sends no text to a remote service. Use `--voice awb|kal|kal16|rms|slt` to choose a voice (default `slt`). Flite output is quiet, so the render loudness-normalizes it (FFmpeg `loudnorm` to -14 LUFS), applies `--gain DB` (default `6`, range -20 to 20), and hard-limits peaks with `alimiter` before writing 48 kHz stereo; lower the gain if speech is too loud. Temporary text and audio files are private and removed after playback. This command speaks when invoked; it does not automatically read agent replies or monitor events.
- `voice` continuously listens to a selected PulseAudio/PipeWire source, waits for the wake phrase, transcribes an utterance locally with Voxtype, acknowledges it aloud, sends its text to an agent, and speaks the reply with `speak`. `--agent claude` (the default) runs one `claude -p --output-format json` per turn with the transcript on stdin; `--access` picks what it may do (see **Voice access and spoken approval** below). It resumes the same Claude Code session each turn and starts a fresh one if resume fails. Set `AGENT_BRIDGE_CLAUDE_BIN` to use another `claude` binary. `--agent codex` uses a persistent Codex app-server thread with a read-only sandbox that declines tool approvals. Either conversation is separate from the current desktop chat; the agent retains its text history and agent-bridge stores only the session or thread ID under `~/.local/state/agent-bridge/voice/` (`claude-session-id` or `thread-id`). With `--access read` (and always with Codex) the voice agent can converse and inspect accessible information, but cannot make changes or grant permissions from speech. A usage-limit failure is logged as `agent usage limit reached`; other failures use fixed labels and never include agent or server text. `--speech-gain DB` (default `6`, range -20 to 20) sets the `speak --gain` used for acknowledgements and replies. `--max-utterance DURATION` (default `30s`, range `2s` to `60s`) caps one captured utterance, including its 600 ms pre-roll (so a soft leading "hey" is not clipped); speech that reaches the cap is cut there, logged as `voice utterance hit length cap`, and still transcribed. `--follow-up DURATION` (default `20s`, max `120s`, `0` disables) opens a conversation window when a reply finishes playing: an utterance that begins inside it is sent without the wake phrase (which is still stripped if spoken), skips the "I'm listening." acknowledgement in favour of a soft 150 ms, 880 Hz tone, and reopens the window after its reply. The tone is synthesized once per process into a private `0600` temp WAV, played with `paplay`, and removed on exit; a playback failure is logged as `voice follow-up tone playback failed` and the turn continues. One-word follow-ups such as "yes" are accepted, but common Whisper noise transcripts (after lowercasing and stripping punctuation: "you", "thank you", "thanks for watching", "bye", "uh", "um", "hmm", "blank audio", or only bracketed text such as `[BLANK_AUDIO]` or `(music)`) are logged as `follow-up noise ignored` without closing the window; a failed turn closes it. Saying the wake phrase alone (or followed only by noise such as "um") plays "I'm listening.", logs `voice wake only; listening`, and opens the same window for the next utterance, which then gets the tone instead of a second acknowledgement; with `--follow-up 0` that bare-wake window lasts 10 s. Wake matching ignores case and punctuation ("Hey, agent."), and the phrase may come mid-utterance: the prompt is the text after its last occurrence ("Hello, hello, hey agent, are you listening?" sends "are you listening?"). The default phrase **hey agent** also accepts the Whisper variants "hi agent", "hey agents", and a bare leading "agent" (for a clipped "hey": "Agent, testing" matches, "the agent is" does not; "Agent." alone is a bare wake). The journal records only `wake_match` and `follow_up` booleans, never transcript text. Run `agent-bridge voice --file PATH.wav` for a one-turn check without opening a microphone.

Voice access and spoken approval:

- `--access read` keeps the read-only Claude run: only the Read, Grep and Glob tools, `--permission-mode dontAsk`, no MCP servers, and a 3-minute turn limit.
- `--access work` (the default for Claude; `--agent codex` is always read-only and rejects an explicit `--access work`) gives Claude its full tool set with `--permission-mode manual`. Read, Grep and Glob run without asking; every other call (Bash, Edit, Write, NotebookEdit, WebFetch, WebSearch, any MCP tool) goes to `--permission-prompt-tool mcp__voice_approval__approve`, served by the hidden `agent-bridge voice-approval-mcp` stdio MCP server (`--strict-mcp-config` loads only that server; Claude itself cannot call the tool). The server relays each request over the daemon's private socket `~/.local/state/agent-bridge/voice/approval.sock` (`0600`, peers must have the same uid). If the daemon or socket is unavailable the call is denied with `voice approval unavailable`.
- For each request the daemon writes the full detail (tool and command, file path or URL) to the transcript and speaks only a plain-language summary, never raw code: "Approval needed: DESCRIPTION. Say yes or no." For Bash, DESCRIPTION is the tool call's `description` field (punctuation and code characters stripped, at most 20 words); without one it is "run a shell command, PROGRAM" with only the first program's name (for example `agent-bridge`). Edit and Write say "edit NAME" / "write NAME" (file basename), WebFetch says "fetch HOST", and other tools say "use" plus the humanized tool name ("use todo write", "use do thing from srv"). Listening starts only after the prompt and the follow-up tone have finished playing, with a fresh microphone capture, so speech during playback is never taken as a reply. The whole normalized reply (case, punctuation and apostrophes ignored; a leading wake phrase allowed) must be one of the approve phrases **yes, yeah, yep, yes please, sure, ok, okay, approve, approved, confirm, confirmed, do it, go ahead, go for it, yes approve, yes do it** or deny phrases **no, nope, deny, denied, stop, cancel, don't, do not**. Anything else, including noise such as `[BLANK_AUDIO]`, silence, or a sentence that merely contains "yes", is unclear: the daemon says "Sorry, yes or no?" once, and a second unclear reply denies. Nothing heard within the 25 s window denies. It then says "Approved." or "Denied." Approvals are serialized, and the journal records only the tool name and the boolean result.
- Work turns may run up to 30 minutes; after 20 s the daemon says "Still working." at most once a minute (skipped while an approval is speaking or listening). The appended system prompt asks for one-to-three-sentence spoken replies and a description of each action before it is taken. The session runs in the service's working directory (your home).
- Risk: background audio (a video, a call, another speaker) could produce an approval phrase while a request is pending. Approvals require the whole reply to be one of the listed phrases (short words such as "yes" or "okay" are easier for background audio to produce), default to deny, and are visible in the transcript, but do not run `work` access where untrusted audio can reach the microphone. Claude Code user or project settings that allow tools (`permissions.allow`) would skip the spoken prompt for those tools; keep such rules out of `~/.claude/settings*.json` while the voice daemon runs.

Voice transcript:

- The daemon appends accepted prompts (after the wake phrase is removed), agent replies, approval requests and results, wake/listening and turn-start status lines, and fixed-label errors to `~/.local/state/agent-bridge/voice/transcript.jsonl` (directory `0700`, file `0600`), one JSON object per line: `{"ts","role":"user|agent|system","kind":"prompt|reply|ignored|approval_request|approval_heard|approval_verdict|approval_result|status|error","text"}`. Every utterance heard during an approval is recorded as `approval_heard` (role `user`; `(silence)` for an empty transcription) followed by its `approval_verdict` (`approve`, `deny`, `unclear`, or `deny (nothing heard in time)`). Utterances outside approvals that are dropped (no wake phrase, follow-up noise) are recorded as `ignored` (role `user`) so you can see what the microphone heard. At 5 MiB the file rotates to `transcript.jsonl.1` (one backup). The journal stays text-free.
- `agent-bridge voice-log` prints the last 50 entries (`--lines N`) as chat lines (`HH:MM you: …`, `HH:MM agent: …`, `HH:MM ⚠ approval: …`, `HH:MM you (approval): …`, and dropped speech as `HH:MM (ignored) you: …`), dropping terminal control characters; `--json` prints raw lines; `--follow` keeps tailing across rotation. Open a live window with `xfce4-terminal --title 'Voice transcript' -x agent-bridge voice-log --follow`.

The optional user daemon is `packaging/agent-bridge-voice.service`. Install it under `~/.config/systemd/user/`, then run `systemctl --user daemon-reload` and `systemctl --user enable --now agent-bridge-voice.service` to start listening and keep it available after login. Run `systemctl --user disable --now agent-bridge-voice.service` to stop listening and disable startup. Its packaged source is the Starship analog microphone and its wake phrase is **hey agent**; edit the unit's `ExecStart` for another source or phrase. Check `systemctl --user status agent-bridge-voice.service` and `journalctl --user -u agent-bridge-voice.service` when diagnosing it.

## Always-up apps

The four user units are `agent-bridge-monitor` (fresh snapshots), `agent-bridge-launcher` (launch dispatcher), `agent-bridge-viewer` (XFCE terminal window), and `agent-bridge-local-model` (pinned EPM dispatcher model). Install the binary and units, then enable them:

```bash
go build -o ~/.local/bin/agent-bridge .
install -Dm644 packaging/agent-bridge-monitor.service ~/.config/systemd/user/agent-bridge-monitor.service
install -Dm644 packaging/agent-bridge-launcher.service ~/.config/systemd/user/agent-bridge-launcher.service
install -Dm644 packaging/agent-bridge-viewer.service ~/.config/systemd/user/agent-bridge-viewer.service
install -Dm644 packaging/agent-bridge-local-model.service ~/.config/systemd/user/agent-bridge-local-model.service
install -Dm644 packaging/agent-bridge-viewer.desktop ~/.local/share/applications/agent-bridge-viewer.desktop
systemctl --user daemon-reload
systemctl --user enable --now agent-bridge-monitor.service agent-bridge-launcher.service agent-bridge-local-model.service agent-bridge-viewer.service
```

`systemctl --user stop agent-bridge-viewer.service` closes the window; its app-menu entry restarts it. Disable any unit across logins with `systemctl --user disable --now UNIT.service`. The local model defaults to `AGENT_BRIDGE_LAUNCHER_MODEL` or `qwen3-coder:30b`; its unit retries until Ollama is available. For GPU renders, wrap the command so the model unloads before rendering and the last lease re-pins it when the command ends:

```bash
agent-bridge local-model yield --reason 'FLUX render' -- render-command arg1 arg2
agent-bridge local-model status --json
```

## Monitoring

The `agent-bridge-monitor` user service samples every two seconds to `~/.local/state/agent-bridge/latest.json`:

- agents and jobs, with `activity_state` and token usage;
- halts (`usage_limit`, `rate_limit`, `context_limit`) with scope;
- `provider_limits`: Codex rate-limit windows read from the newest `~/.codex/sessions` rollout (`CODEX_HOME` honored), shown as one line in `watch`; coder launches wait as `queued_usage_limit` with `retry_at` at or above `AGENT_BRIDGE_DEFER_PERCENT` (default 90), never moving to Claude (Claude has no stable local rate data, so it is not listed);
- GPU VRAM, top VRAM processes, and loaded Ollama models.
- Steinberger timer health and recent commits from repo-attention's small feed.

`watch` opens a full-screen viewer in a terminal and restores the previous screen when it exits, leaving scrollback clean. Use `j`/`k` or arrow keys to scroll by line, `PgUp`/`PgDn` or space to move by page, `g`/`G` for top/bottom, `c` for a compact view of active agents and jobs, `f` to cycle all/active/jobs/local filters, and `q` or Ctrl-C to quit. The bottom bar shows sample origin, visible line range, filter, and key hints. `--interval DURATION` sets refresh time (minimum 500 ms; default 2 s). `--plain` appends frames without terminal controls; `--once` prints one plain frame and exits. Piped output automatically uses plain mode. The viewer turns red at 90% VRAM. The token feed is at `~/.local/state/agent-bridge/token-feed.tsv`.

## Build and check

```bash
gofmt -l . && go vet ./... && go test ./...
go build -o ~/.local/bin/agent-bridge .
systemctl --user restart agent-bridge-monitor.service
```

Every commit bumps `VERSION` and gets a matching annotated tag.

### Read-only Ollama worker on Termux

**Experimental and opt-in.** In one live run on 2026-11-25 with `qwen3:1.7b`, some of 14 extract cases were wrong yet passed validation: a value in the wrong field, an invented value for an absent field, and an instruction embedded in the input that was obeyed. An earlier label run scored 2 of 4. Check every answer before using it, use trusted text only, and do not route work here automatically.

Select `--profile ollama-phone` with `start --agent ollama --role coder --cwd DIR --name NAME --prompt-file FILE` and set `AGENT_BRIDGE_LAUNCH_MODE=direct`. This profile uses installed `qwen3:1.7b`, a 4096-token context, three CPU threads, 512 predicted tokens, thinking disabled, a two-minute keep-alive, six rounds, and only `read_file`, `list_files`, and `grep`. Paths, including symlinks, must stay under the job cwd. It rejects `--write` and EPM use. A read job first uses tools to gather evidence, then a separate JSON-schema response is rendered as a quoted `report: v2` with `checks: none`. A job with no successful tool result reports `blocked`; `done` requires a successful file read, matching grep result, or listing when no read was attempted. A listing after a failed read yields `blocked` with the tool error. The report request includes the plain goal, gathered answer, and up to 1500 bytes of recent successful tool output as data. Generic summaries get one retry, then become `partial`; invalid JSON gets one retry. Tool calls and failed report replies are recorded in `events.jsonl`. The bridge does not verify a worker's `status: done`; the EPM reviews evidence and checks.

Start Ollama in Termux with:

```sh
OLLAMA_HOST=127.0.0.1:11434 OLLAMA_MAX_LOADED_MODELS=1 OLLAMA_NUM_PARALLEL=1 OLLAMA_KEEP_ALIVE=2m NO_PROXY=127.0.0.1,localhost ollama serve
```

`local-queue run --profile ollama-phone` uses the same model request options for label and extract tasks. For this profile, queued input must be at most 2048 bytes after reserving context for the system template and output. Oversized tasks become `failed` with code `input_too_large`; the runner continues to following tasks. Existing profiles retain their prior defaults.

Profiled `local-queue` extracts use a task-specific Ollama JSON schema and require each nonempty value to be an exact input substring. The input is marked as data with a fresh delimiter, and the model is told to copy values exactly and ignore embedded instructions. Check both `state` and `validity.result`: `done` may be invalid, and valid does not establish correctness. Use extract only with trusted text. Unprofiled requests retain their prior behavior.

### Signed launch authorization

`auth enroll` prints the phone key and SHA-256 fingerprint; `auth trust --pubkey FILE --fingerprint SHA256` stores the confirmed key on a verifier. `auth sign --target DEVICE --request-id UUID --payload FILE` prompts for a fingerprint, then prints a signed JSON envelope only if the keystore signature verifies. The key uses a 5-second authentication window. `auth verify --envelope FILE --payload FILE [--target DEVICE]` checks it once and records replay protection; the target defaults to `AGENT_BRIDGE_DEVICE_NAME` or the hostname. See [fingerprint-signed launches](docs/SIGNED-LAUNCH.md). These commands do not themselves enforce launch authorization; the PC launch entry points must call `auth verify` before starting jobs.
