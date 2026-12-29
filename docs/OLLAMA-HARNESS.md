# Carl: Ollama tool harness

## Direct sessions

Run `carl` or `agent-bridge local` from a terminal. Before prompt files, model discovery or session startup, Carl checks for a normal UID and a controlling terminal, rejects passwordless sudo policy and invokes `/usr/bin/sudo -k -- /usr/bin/true` with native terminal input. With a command, sudo's `-k` ignores cached credentials and leaves its timestamp untouched. Only the fixed command runs through sudo. Ordinary commands and file operations then run as the original user for the life of the process. `--model`, `--yes`, and `--prompt-file` require the same startup authentication.

Unattended callers use `carl -worker --prompt-file F` or pipe a prompt into `carl -worker`. Both produce one text response with the coder context limit (32768 tokens by default). The default model comes from the configured `ollama-std` coder profile; `--model` and `--context-limit` override those choices. Direct workers receive the supplied task text only. For a tool-using worker, use the existing bridge admission path, for example `agent-bridge start --agent carl --role coder --cwd WORKTREE --name NAME --prompt-file TASK.yaml --write` for an authorized local assignment. The grant enables host-user commands and files; the working directory is not a sandbox. Phone-originated launches use signed phone admission.

## Spoken replies

At the `carl>` prompt, type `/voice` to hear a short confirmation. Ask a question as usual. Carl prints the answer and reads it aloud through the default audio output. Submitting another line stops playback.

| Command | Effect |
| --- | --- |
| `/voice` | Toggle speech for this chat |
| `/voice on` | Enable spoken replies |
| `/voice off` | Stop playback and disable speech |
| `/voice status` | Show whether speech is enabled |

Speech starts off when Carl launches. Carl reads up to 4,096 bytes of the final reply, skips fenced code blocks and stops playback after three minutes. The complete answer remains on screen. Tool output, progress messages and errors stay silent.

Carl uses FFmpeg's local Flite RMS voice and `paplay`. This feature leaves the microphone alone. Anyone nearby can hear spoken replies, so turn speech off before discussing private details.

Interactive speech uses its own **Carl voice** playback stream at 100% of the synthesized signal. The speaker volume stays unchanged. If speech is silent, check the Carl stream in the audio mixer during playback. A generic `paplay` stream can inherit a saved volume of zero even when the player reports success.

When Spotify is playing and `pactl` can identify its music stream, Carl briefly mutes that stream. He restores it when speech finishes, when you interrupt him or after eight seconds, whichever comes first. Already muted or paused music stays untouched. If Carl is forcibly killed during playback and Spotify stays silent, unmute Spotify in the audio mixer.

## Prompt editing requirements

At an interactive `carl>` prompt, you must be able to correct a typed or dictated line before sending it. These controls must work inside the terminal without a model call.

| Key | Required behavior |
| --- | --- |
| Left and Right | Move the cursor through the line without changing the text. |
| Home and End | Jump to the beginning or end. |
| Backspace and Delete | Remove the character before or at the cursor, respectively. |
| Up and Down | Browse submitted prompts. Moving past the newest entry restores the unfinished draft. |
| Enter | Submit the edited line. |

Editing must preserve UTF-8 text and work across wrapped lines. Timer replies and attention notices must leave the draft available for editing. Recall history must stay bounded and in memory. Clear it on `/clear`, a successful model change, restart or exit. Authentication input must stay outside the editor. Piped input and unattended jobs must retain their existing behavior.

To check draft recovery, submit a prompt, start typing a second one, press Up and then Down. The second line should return unchanged. Press Left and insert a character. Only the corrected text should reach Carl when you press Enter.

Carl keeps up to 100 lines in the current terminal session. In terminals that support bracketed paste, embedded line breaks become spaces so you can review the text before submitting it. The editor counts one column per Unicode code point. Wide glyphs and combining marks can put the displayed cursor out of alignment.

## How Carl handles a long conversation

In an interactive EPM chat, Carl estimates how much of the available conversation space is in use. He first sets aside the system instructions, tool definitions and reply allowance. The percentages below refer to what remains. They are estimates because models count tokens differently.

| Space used | What changes |
| --- | --- |
| Below 55% at startup | Carl uses his usual tone. |
| 55% | He says space is getting tight and favors short replies. |
| 75% | He voices frustration about the space limit and gets more concise. |
| 90% | He prioritizes the essential result and tries to make room by dropping complete older exchanges. |

During ordinary fluctuations Carl waits for usage to fall ten percentage points below a threshold before stepping back down. This keeps a conversation near a threshold from triggering the same warning repeatedly. Clearing older exchanges can bring immediate relief. Your requested detail and format still take priority. If there is no room for a style cue without cutting the newest tool result, Carl keeps the evidence.

When Carl drops older exchanges, he tries to retain a brief excerpt of a recent question and answer in memory. It can omit details. He uses it as background when it fits. He skips likely sensitive exchanges and excludes tool messages and private reasoning. The note disappears on `/clear`, a successful `/model` switch or exit. It costs no extra model call.

These cues apply only to interactive chat. Automated jobs, timer callbacks and phone requests keep their existing behavior.

## Task v1 job gates

For bridge jobs whose prompt begins with a `task: v1` envelope, Carl parses the structured `avoid` and `owns` fields. In an EPM job, `avoid: [commands]` or `avoid: [run_command]` omits `run_command` from every Ollama request's tool list. If the model emits that call anyway, Carl returns `error: run_command forbidden by task v1 avoid` before starting a shell; the attempted call and error remain in the private audit. A writable EPM job with `owns` can write or edit only an exact owned document path within its worktree. Relative and absolute paths, `..`, and existing symlinks resolve to the same canonical path for comparison. Wildcard ownership such as `docs/*.md` or `docs/**` grants no write permission; list concrete files instead. An in-worktree symlink to an owned file is accepted; a link escaping the worktree is refused. This is a per-call check, not a kernel sandbox, and concurrent filesystem changes can race path resolution. The worktree audit still checks the final diff. Coder jobs retain their existing file and command behavior; interactive Carl and prompts without a task v1 envelope retain their existing tool behavior.

Every Carl bridge job with a task v1 envelope must finish with an unfenced, flat report v2 YAML document containing exactly `report`, `status`, `summary`, `checks`, and `detail`, within 50 words. `status` accepts `done`, `partial`, `blocked`, or `failed`; `checks` accepts `pass`, `fail`, `partial`, or `none`. `detail` must be an absolute path. For a writable EPM job with owned paths and `status: done`, the detail file must be a regular file inside the job worktree. If the first final response has invalid report formatting (including an empty reply), Carl makes one additional Ollama request with no tools and a fixed formatting reminder; it cannot execute tool calls on that request. A correctly formatted report with a missing or outside detail file gets no retry, because a tool-free request cannot fix that gate. The retry is recorded as a payload-free `report_repair` event and counts toward the same turn's requests and tokens. Carl saves the raw last response to the job's `result.txt` before validation. If the repair request itself fails, `result.txt` keeps the first response and the job is `failed` (or `halted` at its time limit) with the request error. Invalid formatting after the retry, or a missing/outside detail file in either response, sets job status `failed` with `invalid report v2` in the job error. This checks structure and file location only; it does not verify the summary or check claims. Prompts without task v1 remain compatible.

Carl is an EPM chat backed only by the Ollama server selected by `OLLAMA_HOST`. Build the direct command with `go build -o ~/.local/bin/carl .` and run `carl`; `agent-bridge local` also works. Both accept `--model M` to skip selection, `--prompt-file F` for one turn, and `--context-limit N` to set the context cap for either mode. `N` must be an integer from 1,024 to 262,144 tokens. Carl calls `/api/tags` and `/api/ps` before starting, and marks loaded models with `*`.

Interactive startup optionally reads one model name from `${XDG_CONFIG_HOME:-~/.config}/carl/model`. Set it with `mkdir -p ~/.config/carl && printf '%s\n' 'MODEL_NAME' > ~/.config/carl/model` (or use `$XDG_CONFIG_HOME/carl/model` when set). The saved name becomes the default shown at the model picker; typing another name or number still overrides it for that session. `--model M` takes precedence and skips the picker. `--prompt-file` and bridge jobs ignore this preference. Remove the file to restore the first loaded model default. An unreadable or malformed preference, or a model no longer available from Ollama, produces an error instead of silently choosing a different model. Interactive `/model NAME` changes only the current session and does not write the file.

The model uses Ollama `/api/chat` streaming and native tool calls. Interactive Carl's available tools are `read_file`, `list_files`, `grep` (also `search`), `write_file`, `edit_file`, `run_command`, `request_admin_command`, `spawn_agent`, `list_jobs`, `wait_job`, and `read_job`. Bridge jobs omit `request_admin_command`; coder jobs also omit `spawn_agent`, `list_jobs`, `wait_job`, and `read_job`. Coder delegation calls are denied at runtime before side effects, and the existing administrative runtime denial applies to every bridge job. Carl requests 65,536 context tokens for EPMs and 32,768 for workers by default. It caps each request at the model context length from `/api/show`. `--context-limit N` overrides the default, while the model-native limit still applies. Interactive `/context` shows the effective cap, `/context N` changes it for subsequent turns, and `/context auto` restores the default. A chosen numeric cap survives `/model` changes; auto re-evaluates the new model. `/model` continues to clear conversation. Lowering the cap can improve GPU headroom but does not guarantee another model can load. Carl estimates message and tool schema sizes before each request. He reserves one sixth of the context (up to 2,048 tokens) for replies plus 64 tokens for overhead. He drops the oldest complete exchanges first, then shortens tool results with a visible marker. If the current request still cannot fit, shorten it or raise the cap. Repeated identical calls return a short pointer to the first result. Three identical calls, or nearing the 24-round limit, triggers a request without tools for a final answer. Empty replies get one tool-free retry, then a plain explanation that includes a short thinking excerpt when available. The existing `ask --provider ollama` remains a text completion.

Interactive turns print `Carl: thinking…` while waiting for the model and one short `Carl: TOOL TARGET` line before each tool. Ctrl-C during a turn cancels its model request and active tool, then returns to `carl>`; Ctrl-C at `carl>` exits. A stream with no data for 120 seconds after the response starts fails with a stall error. Model loading before response headers is separate and may take longer.

`grep` has a 30-second wall limit, scans at most 32 MiB total, skips files over 2 MiB, symlinks, binary files, and `.git`, `.cache`, `node_modules`, `build`, `.venv`, and `.ollama` directories. Starting the search inside one of those directories searches it explicitly. It returns at most 20 matches, reports skipped items, and labels partial results when a limit or cancellation stops the walk. `list_files` has the same wall limit and returns at most 1,000 entries. `read_file` accepts optional inclusive `line_start` and `line_end`, returns at most 128 KiB, refuses binary content, and gives total lines plus a next range when truncated. `run_command` kills the shell's process group on cancellation or its 30-second timeout.

Interactive Carl and EPM jobs wake with the EPM system prompt. Carl estimates direct implementation plus verification time against the total time to set up, communicate with, wait for, and review a supervised coding worker. It works directly when the direct total is lower; it delegates when the worker total is lower or isolation or scope favors a worker. Either choice must respect task scope and user authorization, run appropriate checks, and receive review. This owner correction supersedes the older absolute no-code EPM instruction in the home `AGENTS.md`; direct work does not assign a coder role. Explicit `--role coder` bridge jobs receive a coding worker system prompt directing Carl to perform the scoped task in its worktree, respect owned paths and checks, and return report v2. Each prompt includes the role, working directory, and date. Interactive Carl also loads `~/private/chatgpt-handoff/context/README.md` and `20-context/handoff-notes.md` once, on the first turn, as historical user background. The current request and home `AGENTS.md` rules, as modified by the owner correction above, take precedence. The two files must be regular and at most 16 KiB each. An absent archive is silently skipped; an incomplete, unreadable, or oversized archive produces a content-free warning and is skipped. `/clear` and `/model` retain the loaded context for the process. Prompt-file sessions and bridge jobs do not load it; workers still receive only explicitly selected `--context` files. The contents are sent to the model in the system message, not written to Carl's audit or performance logs. Project questions also get a short pointer to the Recent projects section of `~/AGENTS.md` and Git access through `run_command`. On this owner's host, Carl runs as the user without a sandbox: file tools can reach any user-accessible path, and `run_command` uses `/bin/sh` in `--cwd` with a 30-second timeout and 16 KiB output cap. `--cwd` is only the starting directory. Ordinary commands do not gain privileges. Interactive sessions authorize ordinary writes and shell commands at startup. Jobs lack a terminal: without `--write`, writes and ordinary commands refuse; with it, they proceed without prompts. EPM `run_command`, `write_file`, and `edit_file` attempts have `epm_direct_tool_use: true` in the audit log, whether they succeed or return an error. Other calls have `false`. This neutral marker records direct tool use, including document edits and checks; it does not decide whether the EPM chose correctly. New entries no longer contain `epm_violation`; older audit entries keep that historical field. Arguments and outcomes remain recorded. The EPM job worktree audit remains in place. Only an explicit `--role coder` assigns a coder role.

For an administrative action the user directly requests, interactive Carl can propose `request_admin_command` with one explicit `command`. Carl opens the controlling terminal, displays the complete command in quoted form (including escaped control characters), and requires a fresh `y` or `yes` for that action. This confirmation is mandatory even under `--yes`. After approval, Carl runs `/usr/bin/sudo -k -- /bin/sh -c COMMAND` in `--cwd`, with the terminal connected directly to sudo and the command. Sudo applies the host's normal policy and asks for the password through its native prompt; `-k` forces a fresh authentication and does not refresh cached credentials for this command. Carl never handles the password or captures privileged stdout/stderr. The model and tool-result stream receive only a fixed outcome and exit status; the private audit outcome and lifecycle events contain no privileged output. The exact proposed command remains in the audit arguments, as with other tools. Ctrl-C or a caller deadline terminates the sudo process group. This handoff refuses bridge jobs, `--prompt-file`, redirected input, and sessions without a controlling terminal. Carl's EPM direct-versus-delegated work decision still applies.

This is a deliberate risk accepted by the owner for prompt-injection experiments. A malicious file or tool result may induce Carl to read, modify, or execute anything the user account can access. The administrative handoff always needs its separate terminal confirmation. Every tool call, arguments, outcome, session, and preceding tool-result source is appended to private `~/.local/state/agent-bridge/carl/audit.jsonl` (mode 600). `carl audit [--n N]` displays recent JSONL entries locally. The log itself can contain sensitive arguments and ordinary tool outputs; administrative tool outcomes contain only fixed status text. `spawn_agent` still queues through the existing launch approval process; file and tool content remain data in the system prompt.

Each Carl turn also appends one JSON object to `~/.local/state/agent-bridge/carl/turns.jsonl` by default. The directory is mode 700 and the file mode 600. Entries contain the UTC completion time, session ID, model, cwd, outcome (`completed`, `failed`, `cancelled`, or `loop_limit`), a fixed error category when applicable, elapsed milliseconds, per-turn Ollama input/output tokens, model request count, tool call count, and tool error count. A tool that returns an `error:` result marks `tool_failure` while the turn can still complete. The log contains no prompts, replies, thinking, tool arguments/results, or raw error messages. Inspect recent turns with `tail -n 20 ~/.local/state/agent-bridge/carl/turns.jsonl`. If a diagnostics append fails, Carl warns on stderr; it does not change a successful turn's result. A process terminated before a turn returns may leave no entry.

## Chat timers

In interactive Carl, type `ping me in 5 seconds` or `/timer 5s`. Leave the session open. When the timer expires, Carl receives a callback prompt asking for exactly `ping`. The model's answer appears as an assistant message in the same conversation.

For a different response, ask Carl to set a timer and say what you want him to reply with. His `start_timer` tool accepts `duration` and an optional `callback_prompt`. Use whole seconds, minutes or hours, from one second to 24 hours. A session can hold up to 64 pending timers. Expiry starts a text-only model turn. If another turn is running, the callback waits for it to finish. Model response time adds to the delay. Closing Carl cancels pending chat timers. The hourly PC check still runs on its systemd schedule. Private `carl/timers.jsonl` records the timer ID, duration and lifecycle events under the bridge state directory.

## Routine inspection permissions

Launch `carl` normally to inspect bridge unit status, recent journal entries and job logs. Carl can also list matching bridge services and inspect a job directory. For other file reads, Carl has dedicated `read_file`, `list_files`, and `search` tools.

The authenticated EPM can perform ordinary inspection and changes. Administrative commands require separate terminal approval. The [permission regression check](tasks/carl-inspection-permissions-2026-12-01.md) records the commands exercised.

## Event log (0.35.0)

Interactive `carl` and `agent-bridge start --agent carl` jobs share one harness, so both append to `~/.local/state/agent-bridge/carl/events.jsonl` (directory mode 700, file mode 600), whoever started them. `AGENT_BRIDGE_STATE_DIR` moves it with the rest of the state; sessions with different state directories write different logs.

Each line is one object. All events have `v` (schema version, 1), `time` (UTC), `event`, `session` (job ID, or the interactive session ID used by the monitor), `turn` (random per turn, also written to `turns.jsonl`), `mode` (`interactive`, which includes `--prompt-file` runs, `job`, or `other`), and `role` (`epm`, `coder`, or `unknown`).

| `event` | Additional fields |
| --- | --- |
| `turn_start` | none |
| `model_start` | `request` (1-based within the turn), `wait_ms` (wait for the model lease and local lock) |
| `model_end` | `request`, `elapsed_ms`, `usage`, `outcome` (`completed`, `incomplete`, `failed`, `cancelled`), `error_category` |
| `tool_start` | `request`, `call` (1-based within the turn), `tool` |
| `tool_end` | `request`, `call`, `tool`, `elapsed_ms`, `outcome` (`ok`, `error`, `repeated`, `cancelled`, `failed`), `error_category` |
| `loop_guard` | `error_category`: `iteration_limit` or `repeated_calls`; Carl is now forcing an answer without tools |
| `report_repair` | none; Carl is requesting one tool-free report formatting correction |
| `turn_end` | `elapsed_ms`, `usage`, `outcome` (`completed`, `failed`, `cancelled`, `loop_limit`), `error_category` |

`usage` is `{"input_tokens":N,"output_tokens":N}`. `error_category` is one of `model_failure`, `cancellation`, `timeout`, `tool_failure`, `transport`, `model_missing`, `http_error`, `stream_error`, `stall`, `incomplete_stream`, `context_truncated`, or the two guard values. A model request that fails records zero tokens. An `incomplete` request means the stream ended without `done` (`incomplete_stream`), or Ollama reported a length stop or token usage reaching the context cap (`context_truncated`). Carl records available counts, discards the partial reply and any pending tool calls, and marks the turn failed. A `tool_end` with category `cancellation` or `timeout` means the turn's context ended during the tool; its outcome is `cancelled` or `failed`. A tool's own timeout is an `error`. `tool` is a registered tool name or `unknown`. `elapsed_ms` for a tool includes any wait for interactive confirmation, and turn time includes it too. `loop_limit` is a defensive fallback that the current forced-answer logic does not normally reach; use `loop_guard` to find turns that hit a limit. The existing interactive session ID includes a sanitized form of the model name selected at launch. Apart from that, the events contain no model name, working directory, prompt, reply, thinking, tool argument or result, path, or raw error text.

Cost and durability: a turn writes two events, plus two per model request, two per tool call, and any guard. Each append opens the file, takes an exclusive lock, writes one line, and closes. Only `turn_end` calls `fsync` (the `turns.jsonl` summary also does), so process crashes keep completed appends, while power loss or an OS crash can lose events not yet flushed. The lock wait is limited to one second per append. A failed append warns once per turn (twice if the summary also fails) on stderr, or in the job's `stderr.log`, and never changes the turn's result. The next append ends any torn last line first. The logs are not rotated.

## `carl perf`

```
carl perf [--n 20] [--session ID]
carl perf --n 200
carl perf --session 20261129T202515-2246806 --n 50
```

It prints one line of JSON from `events.jsonl` and `turns.jsonl`; it never reads `audit.jsonl` and creates no files. `--n` (1 to 1000) keeps the most recently active turns, after the exact-match `--session` filter. The top level has `v`, `generated_at`, `filter`, `sources`, `aggregate`, and `sessions` (newest first, each with `session`, `mode`, `role`, `first`, `last`, and the aggregate's fields). Statistics are `turns`, `outcomes`, `error_categories`, `usage`, `model_requests`, `report_repairs`, `model_errors`, `loop_guards`, `tool_calls`, `tool_errors`, `tools` (per name: `calls`, `errors`, `cancelled`, `repeated`, `unended`, `elapsed_ms`), `turn_ms`, `model_request_ms`, `model_wait_ms` (each `count`, `total`, nearest-rank `p50` and `p95`, `max`), `turns_without_events`, and `turns_partial_events`.

Turn totals come from the summary when there is one, otherwise from events. Per-tool figures, request latency, model errors, report repairs, and guards come only from events, so per-tool errors can differ from `tool_errors` when a tool is cancelled. An `incomplete` turn has no end record: it is either still running or its process stopped. Summaries written before 0.35.0 count as `turns_without_events`. Each source reports `status` (`ok`, `missing`, or `truncated`) and `skipped_lines` (unreadable lines, including one being written). Missing logs give an empty report with exit status 0; other read errors fail the command. Only the newest 32 MiB of each file is read; `truncated` means older turns are absent and the oldest included turn may be partial. Unrecognized values are reported as `unknown`.

## Upgrading a running Carl

In Carl v1.7.0 or later, type `/restart` at the `carl>` prompt to load the installed executable in the same terminal. Carl asks for normal startup authentication again. The new chat keeps your selected model, working directory and context setting. It starts without the previous conversation or session note. Finish any outstanding chat timers first. Use `/clear` when you just want to forget the conversation without reloading Carl.

For the first upgrade from an older version, type `/exit` and launch `carl` again from the shell. An already running process cannot pick up new slash commands until it restarts.

If the executable cannot be loaded, Carl keeps your chat open. Once the new process starts, the old conversation is gone even if you cancel authentication.

`agent-bridge start --agent carl --role epm --cwd DIR --name NAME --prompt-file F --write` launches Carl in a user systemd unit and records it as `carl` in the normal job registry. `--agent ollama` is a legacy alias for new jobs; historical Ollama jobs remain readable. `--role coder` is an explicit coding assignment. The profile defaults retain the names `ollama-epm` and `ollama-std`; bundled profiles identify Carl and older custom `agent: ollama` profiles still work; set `--profile` to choose another approved profile. For a quick read-only worker, call `spawn_agent` with a plain-language `goal`. Carl generates a short task name. Carl defaults to the local coder and the `ollama-quick` profile. It resolves the repository from the current checkout or linked worktree. A worker-model inquiry from the home directory uses `~/work/agent-bridge`. Specify `repo` for another project. A read-only parent also produces read-only children. Read-only jobs inspect the repository directly. For an authorized writing job, supply owned paths and checks or a complete `task_file`. An optional inline `detail` path adds existing instructions; nonexistent paths are ignored. An existing `task_file` must name a nonempty, existing detail file. Carl generates a private `detail.md` for every request under bridge state, with the role, task fields, constraints, and report v2 instructions, and points the queued `task.yaml` to it. Paths may be relative to `--cwd` or start with `~/`.

The repo must be an existing Git repository root under `~/work`; Codex cannot run the EPM role. Carl checks these rules before queuing. After queuing, it polls launcher status for up to ten seconds. A rejected request returns the rule, a pending request returns `agent-bridge approve ID`, and an approved request returns the job ID. If the launcher has not processed it yet, Carl says it is still queued and provides `agent-bridge request-status ID`; it does not claim that approval is pending. An unresolved repo prompts Carl to ask for a directory in interactive mode and refuses in job mode. `list_jobs`, `wait_job`, and `read_job` inspect resulting jobs. When the owner requests an answer, Carl checks the admitted job and reads its saved result. Queue observations include their sample time. Field errors explain how to correct a malformed request. The turn permits one repair attempt.

Ollama token counts come from `prompt_eval_count` and `eval_count` and are recorded in `turn.completed` events and the job usage field. Jobs wait for existing local model leases so GPU renders can yield the pinned model. Missing models, server failures, and Ollama errors fail the job visibly in `show`.

Carl publishes a private activity record throughout each interactive session. `agent-bridge snapshot` and `latest` use `provider: "carl"`; `watch` labels the row `carl` and shows its model, working directory, phase, age, cumulative tokens, turn/tool counts, and current tool name only. Generic local completions and loaded Ollama models retain `provider: "local"`. The record is refreshed every two seconds, even while awaiting input or a model response. It contains no conversation or tool payload text. A model switch updates the existing session record; distinct Carl processes retain distinct IDs. Exit removes the session from live views, and a crashed process ages out after five seconds.

## Carl desktop grid and GUI launches

`carl desktop` prints version 1 JSON for the current host `DISPLAY`. It reads X11/KWin state with bounded `xprop` and `xdotool` calls. The response includes screen and work-area dimensions, the current desktop, eight row-major cell bounds (`0`–`7`), ordinary visible windows with geometry and intersected cells, occupied and free cell indices, and `can_open_one_cell`. Desktop/dock, hidden, skip-taskbar, and other-desktop windows are excluded. When X11 is unavailable, `available` is false, `can_open_one_cell` is false, and the command exits nonzero. The snapshot never changes window state.

For an ordinary graphical task, Carl first runs `carl desktop`. If `can_open_one_cell` is true, it starts the app with an argv command, for example:

```bash
carl gui -- /usr/bin/konsole --separate
```

`carl gui` repeats the preflight and refuses launch when the grid is full or status is unavailable. It starts the program in a detached session with inherited host `DISPLAY` and `XAUTHORITY`; stdout and stderr go to a mode-600 log under `~/.local/state/agent-bridge/carl/gui-logs/` (or `AGENT_BRIDGE_STATE_DIR`). Its version 1 JSON gives the PID, log path, and preflight snapshot. This survives Carl's ordinary command tool's 30-second process-group timeout. Quote shell arguments normally when writing the `run_command` text; `carl gui` passes them as argv without an additional shell. Use an absolute program path when practical.

After launch, run `carl desktop` again, identify the new window by PID/application and name as available, and confirm its geometry intersects exactly one cell and stays within that cell. The existing KWin tiler places windows; this launcher does not move, focus, resize, or maximize them. If no cell is free, a window spans cells, or an app refuses a single cell, stop and ask the owner. Fullscreen is reserved for explicit owner direction outside this ordinary launcher. Do not disturb existing windows or input focus to make room.

## GPU scheduling for local jobs

The bundled Carl quick, standard, and EPM profiles select `qwen3.5:9b`; the EPM profile uses a larger context window for planning and coordination. Explicit model selection and custom profiles take precedence. The context budget limits tokens per request. It does not allocate a fixed number of GPU bytes.

Agent Bridge processes sharing the same state directory arbitrate local inference on the CPU. A grant covers one model request. When GPU time is available a lone worker proceeds immediately. Under contention, interactive and admission requests have first priority, then EPMs, then workers. A waiter gains one priority level every five seconds up to the interactive level. At equal priority the oldest waiter goes first. A running request finishes before a waiting request can take the GPU. Tool execution releases the grant.

Inspect current contention with `agent-bridge local-model status --json`. The count includes all queued scheduler requests, with details for up to 32. The keepalive process gives foreground work and short gaps between requests precedence over pinning. A GPU yield lease pauses scheduled inference and unloads its named model. Applications calling Ollama directly manage their own requests.

Each model runs in its own Ollama context. Shared GPU load and model switching can affect latency and available VRAM. Replacing the two CLI binaries activates scheduling for new processes. Restart long-running launcher and keeper processes during an idle interval to bring them onto the same policy.

## Termux phone worker

Run Ollama with `OLLAMA_HOST=127.0.0.1:11434 OLLAMA_MAX_LOADED_MODELS=1 OLLAMA_NUM_PARALLEL=1 OLLAMA_KEEP_ALIVE=2m NO_PROXY=127.0.0.1,localhost ollama serve`. On the phone, set `AGENT_BRIDGE_LAUNCH_MODE=direct` and start with `--agent ollama --role coder --profile ollama-phone`. This is an opt-in, read-only job profile for `qwen3:1.7b`; it does not use `/bin/sh`. Reads stay inside the job cwd after symlink resolution, tool outputs are shortened, and the model first gets a concise gather prompt without report instructions. Direct jobs can be stopped with `agent-bridge stop ID`. Ollama generations are serialized. The EPM checks results; the bridge only validates the report envelope.

Read jobs have a separate report request with no tools and a JSON schema. The bridge renders its response as a quoted `report: v2` YAML document, forces `checks: none`, and retries invalid JSON once. The report request includes the goal, gather answer, and up to 1500 bytes of recent successful tool output as data. `done` requires a successful file read, matching grep result, or listing when no read was attempted. A listing after a failed read yields `blocked` with the last tool error; no successful tool result also yields `blocked`. Generic summaries are retried once, then downgraded to `partial`. Reaching `max_rounds` still runs the report phase. `events.jsonl` records tool names, arguments, outcomes, and raw report replies. Stopping a direct Ollama worker cancels its request and records `stopped`. `AGENT_BRIDGE_LAUNCHER` labels launcher-created jobs during `start` and is removed from child worker environments.
