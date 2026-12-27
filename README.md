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
complexity: std
detail: /absolute/path/to/task.md
```

`complexity` is optional; valid values are `quick`, `std`, and `deep`.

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
agent-bridge start --cwd DIR --name NAME --prompt-file task.yaml [--agent codex|claude|carl] [--role coder|epm] [--profile NAME] [--model M] [--fallback-for JOB_ID] [--write] [--spawned-by AGENT_ID] [--context PATH[,PATH...]] [--context-work]
agent-bridge local [--model MODEL] [--cwd DIR] [--yes] [--prompt-file F]
carl [-worker] [--model MODEL] [--cwd DIR] [--yes] [--prompt-file F]
carl audit [--n 20]
carl perf [--n 20] [--session ID]
agent-bridge ask [--provider grok|ollama] --model MODEL [--prompt-file F] [--name NAME]
agent-bridge ask --provider ollama --list-models
agent-bridge request --file launch.yaml | request-status REQUEST_ID
agent-bridge launcher [--once] | approvals | approve [--profile NAME] REQUEST_ID | deny REQUEST_ID
agent-bridge telegram pair | telegram serve | telegram send TEXT | telegram nudge | telegram status
agent-bridge pipe send --peer NAME [--from AGENT] < message.txt
agent-bridge pipe inbox --peer NAME | pipe ack --peer NAME ID... | pipe status
agent-bridge pipe authorized-key --peer NAME --pub FILE
agent-bridge schedule add FILE | schedule list [--json] | schedule show ID | schedule remove ID | schedule run ID
agent-bridge list | show JOB_ID | wait JOB_ID... | stop JOB_ID | ack JOB_ID
agent-bridge snapshot | latest | watch [--interval 2s] [--plain] [--once]
agent-bridge speak --text 'Agent bridge is ready.'
agent-bridge voice --agent claude [--access read|work] --source PULSE_SOURCE --wake-word 'hey agent' [--max-utterance 30s] [--follow-up 20s]
agent-bridge voice-log [--follow] [--lines 50] [--json]
```

- `start` launches a Codex or Claude job in a user systemd unit. Codex jobs are `coder` and Claude jobs are `epm` (engineering project manager: documents, requirements, schedules, planning). The default agent is Codex; `--agent claude` defaults to role `epm` and profile `claude-epm`, while Codex defaults to role `coder` and selects its profile from the task when `--profile` is omitted. `--agent codex --role epm` is rejected. `--agent claude --role coder` is accepted only with `--fallback-for JOB_ID`, naming a Codex coder job that halted on a usage limit (`halt.kind == usage_limit`) while Claude has capacity; the job records `fallback_for`, defaults to `claude-std`, and inherits that job's `cwd` when `--cwd` is omitted. A launcher request may carry `fallback_for` too; the model verdict cannot add or drop it, and a coder request without it still waits as `queued_usage_limit`. Coder requests without `fallback_for` stay queued while Codex is exhausted. Read-only Claude jobs allow Read, Grep, and Glob. Claude EPM write jobs run in restricted mode and receive path-scoped `Edit(path)` permissions (which also govern Write) for `docs/**`, Markdown, README/HANDOFF, and task/report files, with no Bash. An EPM task envelope with `owns` containing a code path is rejected. Claude coder fallbacks retain the existing Go, Make, formatting, and Git Bash allowlist and receive a Tool rules prompt block. On completion, Claude EPM worktrees are audited with `git status --porcelain`; non-document changes set `status: violation`, list paths in `show`, and are logged in `decisions.jsonl`. L1 has no per-tool approval prompt. The planned measured local-model trial is in [local feedback](docs/LOCAL-FEEDBACK.md); it is not implemented. Jobs expose `agent`, `role`, and `depth` in JSON and the live view.
- Ordinary Codex and Claude worker prompts begin with a role block requiring one bare `report: v2` YAML document of at most 50 words. Inside a job, only the named read-only commands are allowed, plus `request` for an EPM and `local-model yield` as a command wrapper. This guard stops accidental recursion; it is not a security boundary. A process that detaches from its parent and clears its environment, or overrides `AGENT_BRIDGE_STATE_DIR`, is not detected. See [worker roles](docs/REFERENCE.md#worker-roles).
- `schedule add FILE` queues a `schedule: v1` entry for approval. `approvals` shows pending additions and removals; `approve REQUEST_ID` installs or removes a systemd user timer and service, while `deny REQUEST_ID` discards the request. `schedule list [--json]` and `schedule show ID` inspect installed entries. `schedule run ID` runs one approved script immediately, with its exit code and log recorded as a job visible through `list` and `show JOB_ID`. Entries live in `~/.local/state/agent-bridge/schedules/`. `local-epm` entries are recognized but refused with `local_epm_not_implemented`.
- `request` queues a `launch: v1` YAML file in a private spool and prints its ID. `request-status` returns queued, pending, approved (with job ID), rejected, denied, or failed. The default spool is `/tmp/agent-bridge-$UID/spool`; override with `AGENT_BRIDGE_SPOOL_DIR`. A coordinator may request only an `epm`; only a running Claude or Carl EPM may request a Codex `coder` or a sub-EPM. The `launcher` user service applies hard rules, asks Ollama for a launch verdict, and creates the worktree before starting the job. `approvals` lists escalations; `approve` and `deny` resolve one. The default model is `qwen3-coder:30b` (`AGENT_BRIDGE_LAUNCHER_MODEL`). The always-up unit is `packaging/agent-bridge-launcher.service`.
- Named profiles select model, effort, and wall clock limit. Without `--profile`, coder jobs use a deterministic complexity score from task v1 fields and owned-file measurements; `show` records the inputs and reason. EPMs default to `claude-epm`. Claude coder usage-limit fallbacks can use `claude-quick` or `claude-std`. `packaging/profiles.yaml` is the default; `~/.config/agent-bridge/profiles.yaml` overrides it (`AGENT_BRIDGE_PROFILES` for tests). See [job profiles](docs/LAUNCHER-PROFILES.md). The viewer includes local Ollama completions and loaded models.
- `--context` passes selected files from the context root to a `start` job under the sharing policy; repeat it or separate paths with commas. Work-sensitive files require `--context-work`.
- `ask` sends one prompt to Grok (xAI API key required) or a local Ollama model and prints the reply. It cannot run tools.
- `local` starts Carl, a tool-using Ollama EPM chat, or runs one prompt with `--prompt-file`. Build the direct command with `go build -o ~/.local/bin/carl .`; `carl` accepts the same options. Without `--model`, it lists installed models and marks loaded models with `*`. `/model NAME`, `/models`, `/clear`, and `/exit` control the chat. In a terminal, interactive Carl sets the window title to `● Carl · DIR — latest request` while working and `○` when idle, so xfce4-terminal shows the task above its menubar. Interactive Carl loads the two concise private handoff files once into its system context when available; bridge jobs and `--prompt-file` do not. The files remain private and are not copied into logs or worker context. On this owner's host, file tools can access any user-accessible path and `run_command` runs on the host as the user. Starting a direct EPM session requires fresh native sudo authentication in a terminal. Carl continues at the original UID, with session approval for ordinary file operations and commands. For unattended text input use `carl -worker --prompt-file F` or pipe the prompt into `carl -worker`. For supervised filesystem or command work use a bridge-managed coder assignment. For an administrative action the user directly requests, interactive Carl can propose `request_admin_command`; it shows the exact command for a fresh terminal confirmation even under `--yes`, then hands the terminal to native sudo password entry. Carl receives only a fixed outcome and exit status, never the password or privileged output. Bridge jobs and `--prompt-file` have no administrative handoff. EPM project-code work still goes to a supervised coding worker. `carl audit` shows the private local tool-call log. New launches also append private, payload-free turn metrics to `~/.local/state/agent-bridge/carl/turns.jsonl`; inspect them with `tail -n 20 ~/.local/state/agent-bridge/carl/turns.jsonl`. Interactive and job sessions also log payload-free turn, model-request, tool, and loop-guard events to `carl/events.jsonl`. `carl perf [--n 20] [--session ID]` summarizes both files as one line of JSON, for example `carl perf --n 100` or `carl perf --session JOB_ID`. This unsandboxed host access is intentional and carries prompt-injection risk. See [local harness](docs/OLLAMA-HARNESS.md).
- Local Carl worker profiles use Qwen3.6 27B with a 32,768-token context budget. Local EPM jobs use Qwen3.5 9B with 65,536 tokens. The CPU schedules each GPU inference request by role and time spent waiting. Inspect the active role and queued requests with `agent-bridge local-model status --json`. [Scheduling policy and overrides](docs/OLLAMA-HARNESS.md#gpu-scheduling-for-local-jobs)
- `start --agent carl` launches Carl in the job registry and user systemd service with `agent: "carl"`. `--agent ollama` is a legacy alias for new Carl jobs; historical `agent: "ollama"` jobs remain readable. The bundled profile names remain `ollama-quick`, `ollama-std`, and `ollama-epm`, and custom `agent: ollama` profiles remain compatible. `ask --provider ollama` stays a separate completion API. The default role is EPM; `--role coder` explicitly assigns coder and gives the job a coding worker system prompt. Coder jobs receive file and command tools but no delegation or job inspection tools; all bridge jobs omit administrative handoff from their tool schemas. Interactive EPM delegation and administrative handoff remain available. Jobs without `--write` refuse writes and commands; jobs with `--write` act without a terminal prompt. For task v1 Carl EPM jobs, explicit `avoid: [commands]` or `avoid: [run_command]` removes `run_command` from the model's tool list and blocks shell execution if it is called anyway; document writes must match an exact owned path. Task v1 Carl jobs require a valid report v2 final response; a badly formatted response gets one tool-free formatting retry, then fails if still invalid while preserving the raw final response in `result.txt`. A missing or outside detail file fails without a retry. The Ollama service adds no general sandbox restrictions. EPM violations are audited.
- Carl's `spawn_agent` accepts structured task fields or an Agent task spec v1 file, builds the launch request, and returns its request ID with `agent-bridge approvals` / `agent-bridge approve ID` instructions. See [local harness](docs/OLLAMA-HARNESS.md).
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

## Always-on StarRupture

### Private display :2

Run the game on a separate GPU-backed Xorg display before enabling these options. The supervisor accepts `--display :2 --launch direct-proton` and checks that the display is ready before each launch. `--steamapps DIR` overrides the default `~/.steam/debian-installation/steamapps`; direct Proton sets the game compatibility environment and launches in a separate transient user scope when `systemd-run` is available, so restarting the supervisor does not kill the game. The default `--launch steam` retains the existing Steam URL launch.

Pass `--input-display :2` to `explorer`, `explorer-mcp`, and `crewmate --angel` (or `crewmate-mcp`). This binds their X window lookup, screenshots, and OS key/mouse commands to :2. Explorer keys are held for 700 ms and ordinary clicks for 500 ms by default on this display; set `--key-hold-ms` and `--click-hold-ms` to adjust them. `--place-hold-ms` defaults to 1200 ms. The private display defaults `--harvest-seconds` to 60 so the full Meteorite Heart recipe can run. The option refuses the inherited display and :0 unless `--allow-user-display` is explicitly set. `--os-input` alone retains its existing behavior. The packaged units show commented example command lines; update your installed units for this configuration.

`agent-bridge game-supervisor` checks the StarRupture process and Crewmate mod heartbeat. If the game is absent, it writes `autostart.flag` to the mod mailbox and launches `steam steam://rungameid/1631270`, then waits up to five minutes for a heartbeat. Repeated failures back off to 30 minutes. It never sends OS keyboard or mouse input or raises a window. The mod handles Continue and character selection in-game. `agent-bridge game-supervisor status` prints `<state>/game-supervisor/status.json`.

Install the game supervisor and explorer user units after installing `agent-bridge` at `~/.local/bin/agent-bridge`:

```sh
mkdir -p ~/.config/systemd/user
cp packaging/agent-bridge-{game-supervisor,explorer}.service ~/.config/systemd/user/
systemctl --user import-environment DISPLAY WAYLAND_DISPLAY XAUTHORITY XDG_RUNTIME_DIR DBUS_SESSION_BUS_ADDRESS
systemctl --user daemon-reload
systemctl --user enable --now agent-bridge-game-supervisor.service agent-bridge-explorer.service
```

The units restart continuously, including after a clean exit. Pause game launches with `mkdir -p ~/.local/state/agent-bridge/game-supervisor && touch ~/.local/state/agent-bridge/game-supervisor/paused`; resume with `rm ~/.local/state/agent-bridge/game-supervisor/paused`. The existing mailbox `captain.stop` also prevents launching. A stale heartbeat while the game runs adds an `[actions-needed]` note; the supervisor does not terminate the game unless started with `--kill-hung`.

The game uses whatever GPU it wants. To pin it to a card under Proton, set `DXVK_FILTER_DEVICE_NAME="<name>"` in the game's Steam launch options. The supervisor does not edit Steam settings. Crewmate `--angel` and explorer actions use the mod mailbox; angel no longer implies OS input. Keep the optional input guard disabled if you do not want it to use OS input.

## Crewmate channel (StarRupture)

Only a running `agent-bridge captain` can start a Crewmate EPM. Captain starts and stops it automatically, with the same mailbox and notes. It uses the `claude-deep` profile and appears as a child job in `agent-bridge list`. To start it manually for a running Captain, pass `--parent-job ID` or set `AGENT_BRIDGE_CAPTAIN_JOB=ID`; other parents are refused.

`agent-bridge crewmate` connects the StarRupture UE4SS Crewmate mod's file mailbox to a separate Claude Code session. The default mailbox is `~/.steam/debian-installation/steamapps/common/StarRupture/StarRupture/Binaries/Win64/ue4ss/Mods/Crewmate/mailbox/`; `--mailbox DIR` overrides it. The bridge waits if the game or mailbox is absent. It begins at the end of `say.jsonl`, so old utterances are not replayed. Each new `crew <text>` console line receives a `thinking…` status and then a reply or fixed error in `reply.jsonl`. Use `--notes PATH` to share a different Captain notes file.

By default Claude sees read-only game and explorer monitoring tools: `game_state`, `player_state`, `inventory`, `hotbar`, `containers`, `quests`, `objectives`, `bindings`, `drone_state`, `nearby`, `find`, `inspect`, `snapshot`, `game_notes`, `explorer_status`, and `map_query`. `objectives` (also in `explorer-mcp`) reads the visible quest HUD and needs Crewmate mod 0.10.0. Game read tools send allowlisted requests to the game and wait up to five seconds. `snapshot` reads cached state and `game_notes` reads shared learned facts from the Captain notes file, optionally filtering lines with `query` and `limit`; output is capped at 16 KB. Built-in file, shell, and web tools are disabled. The Claude session ID is stored privately at `~/.local/state/agent-bridge/crewmate/claude-session-id` (override the state root with `--state-dir DIR`). The journal records turn events and fixed failure labels without player or reply text.

Captain starts the Crewmate EPM with `--angel --watch`, enabling `explorer_pause`, `explorer_resume`, `explorer_run_routine`, `explorer_set_mode`, `explorer_list_routines`, `hotbar`, `hotbar_assign`, and `hotbar_use`. Angel mode tells the crewmate to pause the explorer before acting, resume afterward, and tell the player what it did. Routine commands are recorded with `by: "crewmate"`. The old standalone `agent-bridge-crewmate.service` unit must be disabled and removed from `~/.config/systemd/user/` if previously installed; Captain now owns this child process.

**Watch mode.** `agent-bridge crewmate --angel --watch [--watch-every 5m]` monitors the explorer locally and starts a Claude turn only on a trigger. It follows new lines in `<state>/explorer/routines.jsonl` and the notes file (old entries are skipped) and, every 30 s, reads explorer status from the control socket and the mailbox `state.json`.

| Trigger | Fires when |
|---|---|
| `routine_failing` | A routine has failed 3 runs in a row. Other routines may run in between; its own success resets the count. |
| `no_progress` | No new cell has been visited for 5 min while the explorer is autonomous and not paused. Unavailable status restarts the timer. |
| `death` | `recover_from_death` is logged, a `[death]` note is written, or a `state.json` under 10 s old reports `dead` (the mod may also report this in menus). |
| `exit_lander_failed` | `exit_lander` fails. |
| `quest_stalled` | The current quest title has stayed the same for 20 min while the explorer is autonomous and not paused. A pause or unavailable quest restarts the timer. |
| `input_resumed` | The input lock is cleared. |

The same trigger fires at most once per 15 min (`routine_failing` is counted per routine), and watch turns start at most once per `--watch-every`. A trigger refused by that limit, or while another watch turn is waiting, is dropped. A condition that continues, such as a stall or death, can fire later, but a one-time event such as `input_resumed` is not replayed. While input is locked, no watch turns start. Routine refusals caused by the lock are not counted as failures.

Watch turns wait in the same serial queue as player messages and use their own Claude session (`crewmate/claude-session-id-watch`). The prompt holds the trigger, the current quest, the last 15 routine results without evidence, explorer status, and the death monitor's vitals. The crewmate either bumps the explorer or records an `actions-needed` note with `watch_note`, a tool only watch turns have. Its final text appears in chat with a `[watch] ` prefix. Failed watch turns are only logged. Without `--angel`, `--watch` turns have no operator tools: they can only read, note and chat. The journal records trigger names and fixed failure labels, never model text.

## Captain (StarRupture autoplay)

Captain registers a running job for its lifetime and launches the Crewmate EPM child by default. Use `--no-crewmate` to skip the child. `ask_crewmate` uses their shared mailbox.
`agent-bridge captain` runs a Claude session that observes and plays StarRupture. Use `--goal TEXT`, `--goal-file PATH` (re-read each turn, falling back to `--goal`), `--turns N` (0 means unlimited), `--mailbox DIR`, `--notes PATH`, `--interval DURATION` (default 5s), and `--state-dir DIR`. It stops at the turn limit, on SIGTERM, or when `captain.stop` appears in the mailbox. Each turn's final log line appears in game chat as `[captain]`. A usage limit stops the loop.

Captain sees only its MCP tools: the crewmate read tools, bounded game actions (`move`, `move_to`, `turn`, `look_at`, `jump`, `stop`, `action_status`), `wait` (up to 30 seconds), a game-window screenshot, guarded key/mouse input, `ask_crewmate`, and `note`. Keys default to a 120 ms hold. Each turn includes the newest 40 notes lines, capped at 6 KB. Crewmate answers Captain questions through its own Claude session, separate from the human conversation. Captain notes default to `~/.local/state/agent-bridge/captain/notes.md`; the Captain session ID lives beside them. The optional `packaging/agent-bridge-captain.service` unit is not enabled by default.

## Explorer (scripted)

`agent-bridge explorer` is a scripted Go loop that explores StarRupture and takes notes. It talks to the game mailbox directly and makes deterministic choices without LLM calls. Do not run it at the same time as the Captain: both drive the same character.

```
agent-bridge explorer [--mailbox DIR] [--state-dir DIR] [--notes PATH] [--cell-m 40] [--radius-m 400]
  [--ore-widen-cells 8] [--ore-widen-m 200]
  [--minutes N] [--home x,y] [--food-key 4] [--food-items Food,Bar,Chew,Fluid,Gel,Polifruit,Hydrobulb] [--harvest-seconds 30]
  [--mode autonomous|manual] [--os-input]
```

Explorer uses in-game mod tools for interact, firing, hotbar slots, and container UI. It uses no OS input by default, so it does not take keyboard or mouse focus. If a required mod tool is unavailable, the routine reports `in-game input unavailable: <tool>`. Pass `--os-input` to restore the legacy xdotool behavior. `explorer-mcp` and `crewmate-mcp --angel` also hide raw key and mouse tools unless passed `--os-input`; they expose `input_action`, `ui_take_all`, and `ui_close` instead. Screenshots remain available without activating the game window.

It stops after `--minutes` (0 means no limit), on SIGTERM, when every cell is visited or blocked, or when `captain.stop` appears in the mailbox. Stopping during a move also sends the game `stop`. Remove `captain.stop` before the next run.

**Exploring.** In autonomous mode (the default), being within 15 m of the starting hub's center (`BP_Hub_C`) counts as indoors, and `exit_lander` runs before frontier travel. After a successful exit this check stays off until the next death or `resume`. After 3 failed exits the explorer pauses and writes an `actions-needed` note: leave the lander by hand, then call `resume`. The explorer does not travel after a failed observation. Manual mode idles until a routine is commanded. Home is `--home` (metres) or the player's starting position. The explorer sprints to the nearest unvisited cell, with slight randomness. If a move gets stuck or times out, it tries one cell to the side and then the target again; if that fails, the cell is marked blocked. If the game does not answer, nothing is marked and it retries after 5 s. If a move is cancelled in game, it waits 30 s before trying again; use `captain.stop` to stop it. The grid persists in `<state>/explorer/grid.json`. To change `--cell-m`, `--radius-m` or `--home`, use a new state directory or remove that file.

**Quest policy.** At each stop the explorer reads the HUD quest with the mod's `objectives` tool (Crewmate mod 0.10.0) and uses the first titled objective. Status reports it as `currentObjective` (`title`, `tasks` with cleaned text and `cur`, `target`, `done` counters), and a new title adds a `progress` note, `quest changed: A -> B`. A table in `explorer_quest.go` maps part of a title to routines. These run before frontier travel when no vital is below 30%:

| Title contains | Routine |
|---|---|
| `Meteorite Heart` | `mine_target` with `filter: "MeteOre"`, `prefer: ["TipMeteOre", "MediumMeteOre"]`; on the private display, aim 1.3 m above the ore centre, hold key 1, then fire up to twelve 3 s bursts separated by 1.5 s, stopping when the objective title changes |
| `Base Core` | `place_base_core` on the private display: open the building menu with B, select the first tile at (440,300) scaled from 1920x1080, hold LMB to place, then Q to cancel the next preview. It waits up to 30 s for the HUD title to change. Set `--base-core-x` and `--base-core-y` for a different tile. |
| `Basic Building Materials` | Scan for loaded high-resolution Titanium and Wolfram deposits with Crewmate `ore_scan`, mine each until its HUD counter advances, then enter the lander and open the Basic Item Printer. The explorer saves `<state>/explorer/printer-ui.png`, notes that the printer UI recipe is needed, and pauses. Printing the 120 materials awaits that recipe. Meteorite chunks do not count toward the ore counters. |

The Meteorite Heart policy uses at most 3 ores per title in one run, counting unreachable ones; if the title still has not changed, it writes an `actions-needed` note and goes on exploring. After a failed run it waits 2 min before trying again. For Basic Building Materials, `ore_scan` runs at each stop and between frontier moves of at most 20 s; scan hits are stored by kind and location in `<state>/explorer/map.jsonl` and reused after restart. With no hits, the explorer keeps visiting unvisited cells and expands the search radius by `--ore-widen-m` after `--ore-widen-cells` visits. A deposit is abandoned after at most 40 s of firing without HUD counter progress. A title without a policy gets one `actions-needed` note, `no policy for quest '<title>'`, and exploring continues, including `harvest_nearest_ore`. If `objectives` is disabled, fails or shows no quest, the explorer behaves as it would without it. `--harvest-seconds 0` also disables the policy's mining.

**Routines.** These are fixed sequences based on what worked for the Captain:

| Routine | When | What it does |
|---|---|---|
| `exit_lander` | Within 15 m of the hub center | Opens the inner door with `E` at the starting hub's airlock (`BP_Airlock_StartingHUB`, or the nearest `CrCustomDoor`), steps into the chamber, faces away from the hub center, opens the outer door with `E` and walks forward for 5 s. It succeeds if the player ends more than 12 m from the hub center or the quest list changes. If the player already starts that far out, it does nothing. |
| `recover_from_death` | The player is dead or the respawn screen is up | See **Death** below. Needs Crewmate mod 0.8.0. |
| `look_around` | On operator request | Turns eight times and returns the union of nearby actors. |
| `explore_frontier` | Autonomous travel or operator request | Attempts one grid cell and saves its outcome. |
| `status_report` | On operator request | Reports vitals, location, quests, and the last five routine results. |
| `eat` | Health, hydration or calories below 30% | Assigns each `--food-items` candidate to the `--food-key` slot and uses it through the mod; a vital increase confirms success. If all candidates are absent, reports `no food in inventory`. Only disabled mod tools trigger the old key fallback. After two failures, the automatic reflex waits five minutes. |
| `get_food` | Automatic after no food near the lander, or operator request | Takes all from nearby personal storages and tries `eat` again. If food remains unavailable, notes `no food; need foraging` once and keeps exploring. |
| `loot_container` | Operator request or death recovery | With `near: "x,y"` or a `class` filter, approaches storage or a death drop, presses `E`, waits, presses `F` to take all, and closes with `Q`. Drop disappearance confirms recovery; a consumable found through `hotbar_assign` confirms storage food. |
| `gather_plant` | Hydration below 60% and a Hydrobulb or plant is within 60 m; below 40%, Hydrobulbs come first | Walks to it, looks at it, presses `E` and checks the inventory. Below 40% with no Hydrobulb in sight, it walks to the closest one remembered in `map.jsonl`. |
| `mine_target` | Quest policy, or operator request | With `filter` (default `MeteOre`) and optional `prefer`, picks the nearest untried ore of the first preference found within 400 m, walks to about 3 m (accepting 5 m), looks at it and fires the Harvester as `harvest_nearest_ore` does, for at most `--harvest-seconds` per ore. After each burst it checks for success: the quest title changed or the ore is gone. Otherwise it tries the next ore, up to 3. It does not read the `quests` tool. |
| `harvest_nearest_ore` | The current quest has no policy, an open task in the active quest mentions ore and ore is within 25 m | Walks to the ore, looks at it, presses `1` for the Harvester and holds the left mouse button in 3 s bursts, with a 5 s vent after every two. It lasts at most `--harvest-seconds` (0 disables it), then checks inventory and quest progress. |

**Death and Unstuck.** The explorer reads `dead` and `respawn_screen` from `player_state`, and watches `state.json` while a routine runs so that a death stops it. In autonomous mode, `recover_from_death` then:

1. writes a `[death]` note with the location, likely cause, last vitals and nearest enemy;
2. if the cause is `enemy`, marks the death cell and its eight neighbours as danger, so they are not picked as frontier cells for 20 minutes (this does not reroute paths, and recovery still walks to the death site);
3. selects the lander respawn, at most once every 10 s;
4. collects drops before leaving if the death occurred within 15 m of the hub; otherwise runs `exit_lander` first;
5. walks to each `death_site` drop within 50 m, takes all with `E`, `F`, `Q`, and confirms the drop disappeared.

It gives up on the items if the site cannot be reached, or after 5 failed travel or pickup attempts. There is no limit on repeated deaths: each one starts a new recovery. The pending recovery is kept in memory only, so restarting the explorer forgets it unless the player is still dead. If the explorer starts while the player is dead, with no saved grid and no `--home`, it respawns first so the death location does not become home. In manual mode, run the routine yourself.

After six consecutive failed frontier movement routines spanning at least 60 seconds with less than 1.5 m displacement, the explorer runs `unstuck` at most once per 10 minutes and writes an actions-needed note. The routine requires `--input-display` on a private X display: it opens the pause menu, clicks RESPAWN and confirms UNSTUCK using coordinates scaled independently from 1920×1080 to the current window width and height, then selects the lander through the mod. Death recovery can then retrieve drops. `unstuck` is also available as a manual routine.

Each ore or plant is tried once per run. Key and mouse input use the Captain's `xdotool` helper, which focuses the game window. The routines assume that no game menu is open. With `game-supervisor --display :2`, a game that has sent `hello.json` but has no pawn after 60 seconds receives Space held for 500 ms, at most once every 30 seconds until a pawn appears. On a newly detected game window, the supervisor waits 10 seconds, restarts the `starrupture-display2-wm` user unit, waits 2 seconds, then activates the window. `--wm-unit` changes the unit; an empty value disables this recovery. The explorer control socket also accepts `refocus`; after three consecutive failed routines that used OS input, the explorer calls it automatically. Configure the explorer's `--wm-unit` separately.

Current limits: heat is handled by timing because the Harvester's heat is not read. `gather_plant` only works if the mod's `nearby` reports the plant as an `interactable` or `pickup` with `Hydrobulb` or `plant` in its name; this has not been confirmed in game. Quest matching looks for the English words ore, titanium, wolfram, calcium and meteorite.

**Notes and files.** New actors go once to `<state>/explorer/map.jsonl` (locations in metres). The shared Captain notes file (`--notes`) gets `discovery` entries for new classes, `progress` for successful harvests, and an `actions-needed` summary of what it could not do, every 10 minutes and at exit. A short progress line appears in game chat only when its content changes and at most once every 2 minutes.

**Control and operator MCP.** The explorer listens on `<state>/explorer/control.sock` (0600, same-user peers). JSON-lines requests support `status`, `list_routines`, `run_routine` with `name` and optional `args`, `pause`, `resume`, `set_mode` with `mode`, `refocus`, and `map_query` with optional `kind`, `near`, `radius_m`, and `limit`. Every routine result is appended to `<state>/explorer/routines.jsonl`, including its caller and evidence. A commanded routine pauses autonomous work while it runs. Add the operator MCP server to Claude Code with:

```
claude mcp add explorer -- agent-bridge explorer-mcp --state-dir "$HOME/.local/state/agent-bridge"
```

The MCP server exposes those operations plus game mailbox read and action tools, `hotbar`, `hotbar_assign`, `hotbar_use`, and `screenshot`. Do not drive raw game actions concurrently with autonomous travel; use `pause` first.

The optional `packaging/agent-bridge-explorer.service` unit is not enabled by default.

## Streaming Captain

Run `agent-bridge captain` and, in another terminal, `agent-bridge captain-overlay --addr 127.0.0.1:8095`. If Captain uses `--state-dir DIR`, give the same option to the overlay. Captain writes `captain/stream.jsonl` under that state directory; the overlay reads it locally. `http://127.0.0.1:8095/healthz` reports feed status.

In OBS, add a **Window Capture (Xcomposite)** source for the `StarRupture` window. Above it, add a **Browser Source** with URL `http://127.0.0.1:8095/`, width 1920, height 1080, and a transparent background. The overlay shows Captain's final chat log line, tool activity, turn count, and elapsed time. Interim Claude thoughts are not available in the current Captain JSON response. Going live, including the stream key and Twitch or YouTube connection, is the user's step.

## Input kill switch

Double-tap the Super (Windows) key to stop automated input from agent-bridge. `agent-bridge input-guard` watches for this on X11 with XInput2 raw key events, so it does not grab the keyboard, and a single tap still opens the Plasma launcher. A double tap is two taps within 400 ms in total, each shorter than 300 ms, with no other key in between. Keys injected through XTEST (including `xdotool`) are ignored: they cannot trigger the switch or interrupt your double tap. This also means `xdotool` cannot be used to test it, and keys from XTEST-based remote desktop tools do not count.

A trigger:

- writes `~/.local/state/agent-bridge/input.lock`;
- kills your running `xdotool` processes, including ones agent-bridge did not start, and releases common keys and mouse buttons;
- pauses the explorer;
- if the game mailbox exists, sends `stop` and creates `input.lock` and `captain.stop` there;
- shows a desktop notification.

While locked, the `captain-mcp` and `explorer-mcp` key, click, pointer, and movement tools and the explorer's routines (including its respawn) are refused. Read-only tools, including `screenshot` and the `status_report` routine, still work. A running explorer stays up and paused. A Captain loop that sees `captain.stop` exits.

The switch only covers agent-bridge input and `xdotool`. It does not block other programs that inject input in other ways.

```bash
agent-bridge input status
agent-bridge input lock     # same actions as a double tap
agent-bridge input resume
```

`resume` removes both lock files and `captain.stop`. It does not resume the explorer or restart the Captain: call the `explorer-mcp` `resume` tool, and start the Captain again if you want it. The default mailbox is used for the stop files and request. An MCP server or explorer with another `--mailbox` still obeys the state lock.

Install the user service:

```bash
cp packaging/agent-bridge-input-guard.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now agent-bridge-input-guard.service
journalctl --user -u agent-bridge-input-guard.service
```

The log shows `input guard watching` once it is connected. The unit sets `DISPLAY=:0` and takes `XAUTHORITY` from the user manager's environment (Plasma sets it), falling back to `~/.Xauthority`. The guard needs `xdotool` to release input and `notify-send` for the notification. The lock works even if the daemon is not running, but a double tap is only detected while it is.

## Always-up apps

The four user units are `agent-bridge-monitor` (fresh snapshots), `agent-bridge-launcher` (launch dispatcher), `agent-bridge-viewer` (on-demand tray icon), and `agent-bridge-local-model` (pinned EPM dispatcher model). Install the binary and units, then enable them:

The optional tray viewer targets KDE Plasma on X11 with XEmbed support. Building it requires cgo, pkg-config and the X11 and XFixes development libraries. Install xfce4-terminal, xprop and xdotool for on-demand viewing.

```bash
go build -o ~/.local/bin/agent-bridge .
go build -o ~/.local/bin/agent-bridge-viewer ./cmd/viewer-tray
install -Dm644 packaging/agent-bridge-monitor.service ~/.config/systemd/user/agent-bridge-monitor.service
install -Dm644 packaging/agent-bridge-launcher.service ~/.config/systemd/user/agent-bridge-launcher.service
install -Dm644 packaging/agent-bridge-viewer.service ~/.config/systemd/user/agent-bridge-viewer.service
install -Dm644 packaging/agent-bridge-local-model.service ~/.config/systemd/user/agent-bridge-local-model.service
install -Dm644 packaging/agent-bridge-viewer.desktop ~/.local/share/applications/agent-bridge-viewer.desktop
systemctl --user daemon-reload
systemctl --user enable --now agent-bridge-monitor.service agent-bridge-launcher.service agent-bridge-local-model.service agent-bridge-viewer.service
```

Click the green pulse icon to toggle Agent Viewer or open it from the application menu. Minimizing, closing or pressing `q` ends the terminal session. Reopening starts a fresh view. The tray waits for events while hidden. The separate monitor keeps sampling. After upgrading an existing installation, run `systemctl --user restart agent-bridge-viewer.service` to replace the old always-open viewer.

Disable any unit across logins with `systemctl --user disable --now UNIT.service`. The local model defaults to `AGENT_BRIDGE_LAUNCHER_MODEL` or `qwen3-coder:30b`; its unit retries until Ollama is available. For GPU renders, wrap the command so the model unloads before rendering and the last lease re-pins it when the command ends:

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

## Telegram

See [Telegram channel](docs/TELEGRAM.md) for pairing, the long-poll user service, EPM sessions, approval buttons, and the approval-gated nudge schedule. Telegram bot messages are not end-to-end encrypted.

## Message pipe

The private GitHub repository `quartermeat/agent-relay` carries PC–Termux handoffs alongside the authenticated SSH pipe. Both transports require the enrolled phone signature for job launches. [Signed launches](docs/SIGNED-LAUNCH.md) Run `agent-bridge relay status` to find the latest phone reply and its source. Run `agent-bridge relay sync` for an immediate refresh. The five-minute user timer runs the same Go command through systemd. [Relay operations](docs/RELAY.md)

The [message-only pipe](docs/PIPE.md) uses an SSH forced command to exchange queued JSON messages with a named peer. It never starts jobs or approves actions. `pipe authorized-key` prints an `authorized_keys` line for manual installation; it does not install a key.

## Build and check

```bash
gofmt -l . && go vet ./... && go test ./...
go build -o ~/.local/bin/agent-bridge .
systemctl --user restart agent-bridge-monitor.service
```

Every commit bumps `VERSION` and gets a matching annotated tag.

## nudge

`agent-bridge nudge` watches the Factorio victory EPM's status file and asks the owner Claude session to resume the crew after sustained idle time. It reads `~/.local/state/factorio-victory-epm/status.json` and writes its own atomic status snapshot and append-only events to `~/.local/state/agent-bridge/nudge/`. Watchers can read `status.json` (`idle`, `idle_since`, `reasons`, `last_poke_at`, `last_poke_ok`, `pokes_today`, `last_error`) and `events.jsonl`. The watchdog retains poke and idle timing across restarts.

The default check interval is 2 minutes. A nonworking phase, a game tick frozen for 5 minutes, a source observation older than 10 minutes, or fewer than 12 labs in `line-working` for 10 minutes starts an idle stretch. After 4 continuous idle minutes, nudge runs headless Claude with only `SendMessage` and `ListAgents` allowed and instructs it to send one cross-session message to `agent-bridge-39`. It uses `claude-haiku-5-5` by default to keep pokes inexpensive. It repeats at most every 20 minutes until the crew recovers, then sends one recovery message. Missing or invalid source status counts as idle. The watchdog does not operate the game or restart services.

Run `agent-bridge nudge --dry-run` to inspect decisions without invoking Claude. Flags include `--status`, `--state-dir`, `--to`, `--claude-bin`, `--claude-model`, `--interval`, `--idle-after`, `--repoke-every`, `--working-phases`, `--min-labs`, `--line-working-grace`, `--tick-frozen`, `--stale`, `--timeout`, and `--recovery=false`. The service template is `packaging/agent-bridge-nudge.service`. After installing the binary, copy the unit into `~/.config/systemd/user/`, reload the user daemon, and enable the unit to start it across logins.

## Read-only Ollama worker on Termux

**Experimental and opt-in.** In one live run on 2026-11-25 with `qwen3:1.7b`, some of 14 extract cases were wrong yet passed validation: a value in the wrong field, an invented value for an absent field, and an instruction embedded in the input that was obeyed. An earlier label run scored 2 of 4. Check every answer before using it, use trusted text only, and do not route work here automatically.

Select `--profile ollama-phone` with `start --agent ollama --role coder --cwd DIR --name NAME --prompt-file FILE` and set `AGENT_BRIDGE_LAUNCH_MODE=direct`. This profile uses installed `qwen3:1.7b`, a 4096-token context, three CPU threads, 512 predicted tokens, thinking disabled, a two-minute keep-alive, six rounds, and only `read_file`, `list_files`, and `grep`. Paths, including symlinks, must stay under the job cwd. It rejects `--write` and EPM use. A read job first uses tools to gather evidence, then a separate JSON-schema response is rendered as a quoted `report: v2` with `checks: none`. A job with no successful tool result reports `blocked`; `done` requires a successful file read, matching grep result, or listing when no read was attempted. A listing after a failed read yields `blocked` with the tool error. The report request includes the plain goal, gathered answer, and up to 1500 bytes of recent successful tool output as data. Generic summaries get one retry, then become `partial`; invalid JSON gets one retry. Tool calls and failed report replies are recorded in `events.jsonl`. The bridge does not verify a worker's `status: done`; the EPM reviews evidence and checks.

Start Ollama in Termux with:

```sh
OLLAMA_HOST=127.0.0.1:11434 OLLAMA_MAX_LOADED_MODELS=1 OLLAMA_NUM_PARALLEL=1 OLLAMA_KEEP_ALIVE=2m NO_PROXY=127.0.0.1,localhost ollama serve
```

`local-queue run --profile ollama-phone` uses the same model request options for label and extract tasks. For this profile, queued input must be at most 2048 bytes after reserving context for the system template and output. Oversized tasks become `failed` with code `input_too_large`; the runner continues to following tasks. Existing profiles retain their prior defaults.

Profiled `local-queue` extracts use a task-specific Ollama JSON schema and require each nonempty value to be an exact input substring. The input is marked as data with a fresh delimiter, and the model is told to copy values exactly and ignore embedded instructions. Check both `state` and `validity.result`: `done` may be invalid, and valid does not establish correctness. Use extract only with trusted text. Unprofiled requests retain their prior behavior.
