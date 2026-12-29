# Agent bridge handoff

## v1.9.1 Audible speech over Spotify

The generic player stayed at 0% throughout a two-second probe. A separate Carl voice stream stayed at 100% through a spoken test. An open v1.9.0 Carl prompt calls the installed `carl speak` executable for each reply, so it can use the corrected stream immediately. To enable automatic Spotify muting, use `/restart`, authenticate for a fresh chat and enter `/voice on`. See [spoken replies](OLLAMA-HARNESS.md#spoken-replies) for timing and recovery.

## v1.9.0 Spoken replies at the Carl prompt

Type `/restart` in an older Carl session to load the installed update and authenticate for a fresh chat. Then enter `/voice`. Carl says “It's Carl. Voice is on.” The same command turns speech off. See [spoken replies](OLLAMA-HARNESS.md#spoken-replies) for controls and playback limits.

## v1.8.1 Keeping evidence from several file reads

When Carl runs out of room for another tool request, he can answer using the evidence gathered so far. A large file could previously crowd out an earlier read. The final request now shares available space across the last three file reads in the current turn, then gives remaining space to the newest reads first. Omission notices still indicate partial results. Ordinary requests keep their existing behavior.

Use `/restart` at a convenient stopping point to load an installed update. This starts a fresh chat and requires authentication.

## v1.8.0 Arrow keys at the Carl prompt

Interactive Carl now supports editing before submission and recalling previous lines. Up retrieves an earlier line and Down past the newest entry restores the draft. The [prompt editing requirements](OLLAMA-HARNESS.md#prompt-editing-requirements) cover navigation, history, privacy and terminal behavior. Sessions running v1.7.0 can load the new version with `/restart`. Earlier versions require `/exit` followed by `carl` at the shell.

## v1.7.0 Restart from the Carl prompt

Type `/restart` to pick up an installed update in the same terminal. The fresh chat keeps the model, working directory and context setting. Startup authentication still runs. Earlier versions need one manual relaunch. See [upgrading a running Carl](OLLAMA-HARNESS.md#upgrading-a-running-carl).

## v1.6.0 Terminal Carl responds to context pressure

Start a fresh interactive Carl session to hear the new cues. Carl signals strain and frustration as the conversation fills and favors shorter answers when space is tight. At peak pressure he can keep a short in-memory note about a completed exchange and trim older history. He signals relief when room returns. See [how Carl handles a long conversation](OLLAMA-HARNESS.md#how-carl-handles-a-long-conversation) for thresholds and reset behavior.

The regression tests use simulated Ollama replies at 8,192 tokens. They check outgoing style instructions, the context budget, session notes and recovery. Actual phrasing and reply length depend on the model.

## v1.5.1 Carl answers when tool calls fill the context

AB-040 occurred after five rounds of research on a short question. When a turn with tool calls no longer fits after compaction, Carl tries to answer using the evidence already gathered. Removing the tool definitions frees space for recent results while preserving the reply allowance. A successful fallback records a `loop_guard` event with category `context_budget`. Oversized initial requests still return a budget error.

Restart interactive Carl to pick up the change. The regression test uses simulated Ollama responses at 8,192 tokens and checks that a further tool request cannot run during the final answer.

## v1.5.0 On-demand Agent Viewer

On KDE X11 the viewer starts as a green pulse in the tray. The menu opens it and a tray click toggles it. Minimizing ends the dedicated terminal to release resources. Filters and scroll position reset on reopen. The monitor unit remains independent. Follow the installation steps in [the reference](REFERENCE.md#always-up-apps) and restart only the viewer after an upgrade.

The Go lifecycle tests and desktop entry validation passed. Plasma registered the 24×24 icon. The hidden preview used 4.88 MiB with no measurable CPU increase over eight seconds. KDE activation worked with a simulated terminal, including reopen after minimize and duplicate prevention. The desktop was full, so real terminal placement and KWin minimize handling remain unverified.

## v1.4.0 Termux and workstation integration

The Termux widget and activity hooks now share the workstation branch. The optional `ollama-phone` profile requires an explicit read-only coder request. Existing profile overrides must add the profile from `packaging/profiles.yaml` before use. Phone-originated PC jobs still require signed admission. See [the reference](REFERENCE.md) for worker restrictions. The watchdog and sample tasks are drafts.

Both Go packages passed on Linux. Widget and hook tests used Linux fixtures. Native Android verification remains open. The older local and remote tags for 0.27.0, 0.28.0, 0.29.0, 0.31.0 and 0.32.0 point to different objects. Preserve them when fetching or publishing.

## v1.3.1 Carl reply space and incomplete streams

Restart interactive Carl to pick up AB-038. At an 8,192-token cap Carl now budgets 1,365 tokens for a reply before sending the request. He may discard older exchanges or shorten tool results to fit. The estimate depends on the model tokenizer. If a reply still hits the limit, Carl reports the cutoff and discards partial tool calls. Check `model_end` in `carl/events.jsonl` for `context_truncated` or `incomplete_stream`. Earlier tool calls that already finished remain in effect.

## v1.3.0 Interactive command help

Type `/` or `/help` at the `carl>` prompt and press Enter. Carl prints the local command list without starting a model turn or changing conversation history. Run terminal commands in a shell. The optional `carl-crew` entry appears when that executable is on the search path.

Start a fresh Carl session after upgrading. A running process keeps its original command handlers.

## v1.2.0 Managed Carl jobs on a second Ollama server

Managed Carl jobs can start in a transient service with a different environment from the launcher. To select a local server for a job, match the exact model in `~/.config/agent-bridge/profiles.yaml` with an entry in `~/.config/agent-bridge/model-hosts.json`.

```json
{
  "muse-glimmer-1.5:latest": {"port": 11439, "context_limit": 8192}
}
```

Start the model server separately and check its tags before switching profiles. Mapped jobs connect to IPv4 loopback. Omit `context_limit` to use automatic sizing. An explicit `OLLAMA_HOST` in the worker environment takes precedence over the whole mapping. Unmatched models retain the usual local endpoint. A malformed file can prevent jobs from starting.

Interactive Carl and launcher verdicts have separate settings. After changing profiles, verify a read-only job with `agent-bridge show JOB_ID` and check the matching model events in the Carl telemetry. To revert, restore the previous profiles before removing the mapping.

## v1.1.0 Carl delegation

A quick inspection can use `spawn_agent` with a plain-language goal. Carl resolves the current Git repository, including linked worktrees. From home, a worker-model inquiry uses the Agent Bridge repository. The local quick coder runs read-only. The EPM reports launcher request IDs and admitted job IDs separately. When asked for the worker answer, Carl reads the completed job result. Queue observations are timestamped.

## v1.0.0 Carl session entry

Start an EPM session with `carl` at your terminal. Sudo asks for fresh authentication before Carl contacts Ollama. The session runs under your user account. Ordinary file edits and commands use the startup approval. Administrative actions continue through their separate terminal confirmation. The `agent-bridge local` alias uses the same entry point.

For one unattended text response, pipe a prompt into `carl -worker` or use `carl -worker -prompt-file FILE`. Tool-using workers launch through the managed coder job interface. Migrate any unattended direct caller that previously used `carl -prompt-file` to the worker flag. The Factorio Crew and Guard controllers share one such caller.

Terminal verification on the workstation observed the real sudo prompt and cancelled it before credential entry. A fixture exercised the successful authentication path and ordinary shell and file operations. See the [Carl session guide](OLLAMA-HARNESS.md#direct-sessions) and [sudo command authentication semantics](https://man7.org/linux/man-pages/man8/sudo.8.html).

## v0.68.0 local GPU scheduling

Agent Bridge schedules local inference on the CPU at model-request boundaries. The bundled Carl worker profiles use Qwen3.6 27B at 32,768 context tokens. The local EPM profile uses Qwen3.5 9B at 65,536. For grant ordering, queue inspection and model overrides, see the [scheduling policy](OLLAMA-HARNESS.md#gpu-scheduling-for-local-jobs).

Two concurrently submitted jobs completed through the installed bridge on a 24 GiB RTX 3090 Ti. Status showed an active EPM and one queued worker. The worker acquired the GPU after the EPM finished. Ollama reported full GPU placement for both models at their requested context lengths. The worker spent about 75 seconds waiting for its first grant and one millisecond waiting for its next grant. Other Ollama clients were active during the test. Applications using a separate Bridge state directory, earlier binaries or direct Ollama calls can affect latency. During keeper startup, one combined status query exceeded the monitoring timeout. A subsequent sample captured the grant and queue.

The complete Go suite and focused race tests passed. Both interactive and bridge executables were installed with local rollback copies. The launcher and keeper were restarted. New interactive sessions on the workstation use the smaller EPM model.

## v0.66.0 Signed relay-reader and supervised coder

The PC admits two additional signed payloads through the existing phone SSH and Git relay entry points. The relay reader gives Carl bounded metadata for recent inbound relay messages, pending relay tickets and the phone's pipe inbox. The coder profile gives Carl one fixed FizzBuzz assignment and a single Codex child in a new private Git repository. The child can write its workspace. Its shell has no network. The bridge checks the three generated Go files in separate Bubblewrap namespaces and compares the CLI's output against the expected fifteen lines.

Request `5e2f8a41-9c3d-4b7e-a6f0-1d8c2b9e7a53` identifies the communications thread. Each new launch uses its own signed UUID. The phone receives parent and child IDs, progress and a final disposition. See the [signed launch protocol](SIGNED-LAUNCH.md) for both payloads and the signing command.

The host checks used temporary keys and isolated state. Device acceptance uses the enrolled Android key and requires the owner's fingerprint. For a terminal pipe delivery failure, inspect the parent job's local result and delivery error before retrying. A supervisor timeout can leave stale child status. Inspect process identity before acting on that record.

## v0.65.0 Signed phone job launches

The PC uses the enrolled P-256 signing key to admit handset jobs from the restricted SSH pipe and the private Git relay. Both use the same durable request and operation records. Text payloads request one tool-free Carl response. A signed commission brief can produce a private Markdown document. A prior unsigned relay ticket, local review annotation, or retransmission cannot commission an additional worker. Local workstation jobs retain their own authority.

Use the [signing and retry protocol](SIGNED-LAUNCH.md) for exact bytes and transport receipts. The PC can verify an enrolled public-key signature. Android controls fingerprint prompting and Keystore policy. A live test requires a fresh handset signature.

## v0.64.4 Remote Carl commission requests

Inbound relay commissions use writable EPM jobs with shell commands explicitly excluded. Carl now receives instructions for reading the local assignment, supervising workers and writing owned documents. The task detail carries the commission-specific requirements. The launcher checks dispatch authorization, and the harness enforces document ownership.

A two-turn CLI check against a local Ollama fixture used the relay intake directory structure, a synthetic assignment and the commission envelope. Comparing the installed baseline to the release candidate, the initial request fell from 7,604 to 4,267 bytes (44%). After writing the report, the next request fell from 7,811 to 4,474 bytes. Both jobs wrote the expected document and returned report v2. The fixture measures serialized request bytes, not live model speed. The permission test also verifies that a commission cannot overwrite its source. Direct implementation reused the existing task access checks.

## v0.64.3 Read-only Carl bridge requests

On December 8, read-only EPM job `20261209T015138-952373` completed one Ollama request in 63.7 seconds, consuming 1,686 input tokens and producing six output tokens. The event log recorded zero milliseconds waiting for the model lock and zero tool calls. It did not break out model loading or prompt evaluation time.

`agent-bridge start --agent carl --role epm` now sends a shorter system prompt for read-only jobs. It retains the EPM's scope, evidence, delegation and approval rules. Structured tasks still receive the report format. The advertised tools exclude writes, edits and shell commands when the job lacks write access. The runtime continues enforcing permissions on returned tool calls.

A before/after CLI check launched the same readiness prompt into separate private job registries with a local Ollama fixture. Both jobs returned `ready`. Serialized request size fell from 7,460 to 3,116 bytes (58.2%), and the tool list fell from eleven to eight. The writable EPM control measured 7,460 bytes in both builds. Live model latency was not measured. The EPM made this localized change directly because delegation overhead exceeded the implementation time.

## Steinberger notifications on December 8

The watchdog reported a failed repository scan every five minutes. The Git metadata for the three December 7 PC relay worktrees is under `/tmp/speediance-relay-dec07/.git`. Git could read it in the login shell, while the scan service's private temporary directory hid it. The user unit override `~/.config/systemd/user/repo-attention.service.d/relay-worktrees.conf` makes that directory visible with `BindReadOnlyPaths=-/tmp/speediance-relay-dec07/.git`. This relies on the backing checkout continuing to exist. Retire the override when those worktrees are retired or their Git metadata moves.

At 20:46 Eastern on December 8 the scan completed across 282 repositories. Both oneshot services exited successfully, both timers were active, and the bridge reported Steinberger healthy. Verify with `agent-bridge latest` (the `steinberger` field) and `systemctl --user show repo-attention.service steinberger-wd.service -p Result`. The EPM handled the host diagnosis directly because checking the live service and notification panel was faster than setting up a worker. KDE accepted 244 close actions on popups matching both the watchdog sender and unhealthy-timer title. A follow-up check found zero matching popups. Plasma Shell crashed and restarted automatically while its notification history was being checked. Its user service and notification D-Bus endpoint recovered. Retention of unrelated history is unverified.


## v0.64.1 Model selection

Carl checks the model before opening a session and before switching with `/model NAME`. A missing selection lists installed names. Ollama resolves aliases via its metadata endpoint. A rejected switch preserves chat history and the current model. If a model disappears during a chat, the failed turn stays in the performance log and the session returns to ready with recovery instructions. The EPM handled this localized fix directly to avoid worker setup time.


## v0.64.0 Owner-first relay intake

The relay now contacts the owner, then offers the request to existing available EPMs. If nobody takes it, local Carl owns planning and supervised worker dispatch. BOE means basis of estimate and SOW means statement of work. Two isolated bridge workers implemented the routing and commissioning pieces while the EPM integrated delivery, local scope and verification. [Operating commands and handoff timing](RELAY.md#who-takes-a-new-request)

An isolated CLI exercise used a fixture GitHub transport and model and the actual bridge and launcher. The owner read the request and supplied project scope, an existing EPM passed, and the fallback wrote its design package. The launcher started the requested child in a separate Git worktree, where the child wrote its review. Both jobs completed and polling again returned the original job ID. The full Go suite, targeted relay tests and vet passed. This verifies orchestration independently of model quality.


## v0.63.0 Crewmate EPM

Captain now registers its lifetime as a job and starts a `claude-deep` Crewmate EPM child on the shared mailbox and notes. Standalone crewmate starts are refused; `--no-crewmate` keeps the old Captain-only flow. Disable and remove any previously installed standalone crewmate user service.

## v0.62.1 Carl's stuck observability job

The December 7 hourly check at 21:00 Eastern was healthy. Carl still reported a stuck November 29 observability job. Issue AB-027 identifies a missing Claude executable. The launcher had written its queued record before looking up the executable, and returned the error without updating that record. Bridge launches now record a terminal failure and its cause when executable lookup fails. The regression test exercises the normal start path.

Job `20261129T205257-2360514` completed the same fallback assignment and v0.35.0 shipped it. The original `20261129T205240-2359506` had no worker and its systemd unit was absent. The EPM handled this small fix directly to avoid worker setup time. Running `python3 docs/tasks/retire-observability-fallback.py` as the workstation owner saved the original private record beside the job as `job.before-retirement.json` and marked that launch stopped with the replacement ID. A fresh `carl attention` returned zero incidents. The running interactive session logged the resolution at 21:05 Eastern on its next attention poll. The hourly timer and two-second bridge monitor remain active.

## v0.62.0 Shared PC and phone task status

The PC commissioned three EPMs for the December 7 relay request. PC-local Carl replied `ready` on `gemma4:26b`, job `20261208T014523-152901`. The canonical JSON in the private relay records the original request, EPM jobs, ownership and task states. The sync checks repository identity and private visibility before it reads each snapshot. Carl can read the local status index, and repeated claims resolve to the original PC job. The phone must report its readback and complete the authenticated SSH acceptance check. [Shared status and privacy checks](RELAY.md)

## v0.61.0 Agent Relay

The PC EPM owns follow-up in the private PC–Termux relay. The systemd user timer invokes the Go poller every five minutes and records outcomes in the journal. `agent-bridge relay status` exposes immutable message links, last success and any poll error. Carl's attention context includes a reference to the most recent inbound phone message. The live December 7 reply confirmed the phone's wireless ADB connection to the Gym Monster and a read-only account check. SSH peer enrollment and a direct message round trip remain open. [Operations and authority](RELAY.md)

## Standing priority for Carl

The owner’s first priority for the agent managing Carl is to make Carl the best local model harness, regardless of which model runs behind it. Use real tasks from interactive sessions and spawned workers to identify where Carl loses time, misuses a tool, or reports success before verifying the result. Prioritize fixes that carry over when the owner switches models.

Evaluate changes with comparable tasks across available backends. Record whether Carl achieved the requested outcome, how long it took, which tools failed, and what recovery cost in tokens or user intervention. Label findings observed with only one model so future sessions know what still needs verification.

## Carl chat timer callbacks (2026-12-01)

An interactive timer now wakes Carl with a prompt. The default asks for one word, `ping`. An explicitly requested callback can produce a different reply. The chat retains the model-authored answer. See the [harness guide](OLLAMA-HARNESS.md#chat-timers) and [timer verification](tasks/carl-chat-timers-2026-12-01.md).

Tucked behind the bell log is [the night baker’s four-hole receipt](.night-bakery/receipt.md).

## Carl diagnostic confirmations (2026-12-01)

The owner reported repeated permission prompts while Carl inspected a stuck bridge job. The default interactive session now runs narrowly recognized read-only diagnostic commands directly. See the [permission regression check](tasks/carl-inspection-permissions-2026-12-01.md) for examples and verification.

## Carl session supervision (2026-11-30)

The interactive EPM reads the hourly PC check and bridge sessions on ordinary turns. While idle he triages new incidents every minute, logs their transitions, and surfaces decisions that need the owner. Use `carl attention` for a machine-readable view. See the [systems check guide](CARL-SYSTEM-CHECK.md) and [verification record](tasks/carl-session-attention-2026-11-30.md).

## Carl desktop grid and graphical launches (2026-11-30)

The owner uses at most eight occupied cells in a 4×2 KDE/KWin grid. Ordinary agent GUIs get one cell; fullscreen requires explicit owner direction. `carl desktop` provides a read-only JSON snapshot of the current work area, windows, and occupied/free cells. `carl gui -- PROGRAM [ARG...]` refuses to launch when the grid is full or unreadable, starts the GUI detached with private logs, and leaves existing windows and focus alone. Carl's prompt requires a preflight and post-launch fit check. On this host the usable area measured 3440×1396, each cell 860×698, and the read-only live snapshot found all eight cells occupied. `carl gui -- /bin/true` refused without launching. Host `go test ./...` passed in 148.367 seconds; vet, gofmt, and diff checks passed. Both v0.55.0 binaries were installed with verified hashes and private backups; the installer restarted interactive Carl and left the game running. See `docs/CARL-GUI.md`, `docs/tasks/carl-desktop-grid-report-2026-11-30.md`, and `docs/tasks/carl-desktop-grid-host-2026-11-30.md`. A visible app launch awaits a free cell; the grid is currently full.

## Carl time-based delegation and dependencies (2026-11-30)

The owner replaced the absolute EPM no-code rule with a time-based choice: Carl may implement directly when that plus verification is faster than worker setup, communication, wait, and review. The home guide and its repo-attention copy record the rule. Carl's prompt follows it; new audit entries use neutral `epm_direct_tool_use` instead of labeling permitted direct work a violation. The owner also authorized Carl to install needed system-wide dependencies. Interactive privileged installs go through `request_admin_command` without a `sudo` prefix and still need exact terminal approval; ordinary `run_command` rejects direct `sudo`. Python virtual environments are optional. v0.51.0 passed the full suite and vet. The v0.51.1 build is installed with verified matching binary hashes and private backups; interactive Carl was relaunched on the new binary without restarting the game or Ollama. Repeating the installer on the unchanged build preserved the session. For future builds, repeat the install-and-restart flow. See `docs/CARL-DEPENDENCIES.md` and `docs/tasks/carl-v051-host-activation-2026-11-30.md`.

## Steinberger watchdog recovery (2026-11-30)

The watchdog alert was caused by `repo-attention.service`, not Carl. The scanner first failed on a root-owned mode-600 Carl task report; its tracked 0644 permissions and user ownership were restored. A full scan then hit the old 160 MiB/10% CPU/120-second service limits. Repo-attention v0.3.3 raised bounded user-service limits to 2 GiB, one CPU, and five minutes. The scan completed 215 repositories in about four seconds, with 1.23 GiB peak memory and no swap; `repo-attention --watchdog` exited zero. See `docs/tasks/steinberger-scanner-timeout-report-2026-11-30.md`. Carl, Ollama, and StarRupture were not restarted.

## v0.49.0 Carl context and hourly timing (2026-11-30)

Reviewed follow-ups reduce Carl's default context request to 32,768 tokens, add bounded `--context-limit N` and interactive `/context N|auto`, and add optional `accuracy` to schedule v1. Carl's hourly schedule requests `accuracy: 1s`; existing schedules retain their prior behavior. The earlier Carl coder attempt on this feature failed with malformed Ollama tool-call JSON after 162,667 input/3,536 output tokens; its partial one-line edit was preserved and a Codex worker completed the patch. The combined host suite and vet passed. Both v0.49.0 binaries were installed with verified hashes and private backups; the approved hourly timer is enabled with `AccuracyUSec=1s` and the next trigger at 20:00 EST. A manual check returned `ok`; running Carl, Ollama, and game processes were preserved. The interactive Carl process will pick up the new context default when next relaunched. See `docs/tasks/carl-context-cap-fallback-report-2026-11-30.md`, `docs/tasks/carl-hourly-accuracy-report-2026-11-30.md`, and `docs/tasks/carl-v049-host-report-2026-11-30.md`.

The first v0.48.0 automatic systems check ran at 19:00:11 EST, returned `ok`, and appeared as completed bridge job `schedule-773657f7d6b7058900e90bb8`. Its timer had systemd's default `AccuracyUSec=1min`, hence the 11-second delay. The next run was scheduled for 20:00 EST. Carl's first gpt coder smoke completed in 14.9 seconds with a valid final report, no delegation calls, and 9,865 input/1,722 output tokens; the report required two factual link/status corrections. See `docs/tasks/carl-gpt-coder-smoke-review-2026-11-30.md`.

## v0.48.0 Carl coder identity and model-free system check (2026-11-30)

Coder bridge jobs now receive a coding-worker system prompt instead of Carl's EPM prompt; delegation and job-inspection tools are absent from their model schema and denied at runtime. Bridge jobs also omit administrative handoff. A deterministic `carl system-check` command records private JSONL checks for bridge freshness, Ollama HTTP, GPU VRAM, available memory, and home disk; `--latest` reads the last record. Full Go tests and vet passed on the host after the worker sandbox blocked loopback tests. Both v0.48.0 binaries are installed with private backups. The approved hourly user timer is enabled; a manual check returned `ok` at 23:53 UTC. See `docs/CARL-SYSTEM-CHECK.md` and `docs/tasks/carl-v048-host-report-2026-11-30.md`.

Interactive Carl on `gemma4:26b` returned CUDA OOM while StarRupture and pinned `gpt-oss:20b` shared the 3090 Ti. Use `/model gpt-oss:20b` while the game stays on this card; reassess after moving the game to the planned 3060. See `docs/tasks/carl-game-model-choice-2026-11-30.md`. Existing Carl processes retain their current model until changed in chat.

The owner switched Carl to `gpt-oss:20b`; `ollama ps` showed that model alone. Five initial completed gpt turns took 0.5–17.2 seconds, while earlier brief gemma4 turns took roughly 40–57 seconds (different prompts). The current interactive Carl process predates the v0.48.0 binary install; it continues its existing session.

## Late 2026-11-30: worker selection and screenshot request

The owner asked to favor Claude or Carl workers when they use fewer tokens. Carl's v0.44.0 live EPM document review succeeded but took 242.7 s and 33,168 input/2,324 output tokens. A subsequent one-line `VERSION` coder task made no edit after 32,066 input/9,836 output tokens and attempted `spawn_agent`; it was stopped. Use the local model selectively, with observed per-task cost and reliability. See `docs/tasks/carl-smoke3-review-2026-11-30.md` and `docs/tasks/carl-v0441-worker-selection-2026-11-30.md`. The bridge stop command failed while the job service was live; AB-028 records the workaround.

A full-monitor screenshot was captured privately and a separate clean StarRupture window screenshot and X blurb were prepared. X was not connected, so nothing was posted. See `docs/tasks/carl-x-post-2026-11-30.md`.

## v0.44.0 Carl report repair and dedicated GPU plan (2026-11-30)

Carl task v1 EPM jobs with `avoid: [commands]` no longer advertise `run_command` to Ollama; a runtime denial remains. A malformed report gets one tool-free formatting retry, counted by `carl perf` as `report_repairs`. A missing or outside detail file still fails without a retry. Go tests, vet, and formatting passed. Both v0.44.0 binaries were installed after private backups, with hashes/owners checked and no process restart. Live EPM smoke 3 completed with a valid report, zero command calls, one repair event and no skipped log lines; the short review took about four minutes, so efficiency remains open. See `docs/tasks/carl-report-fallback-report-2026-11-30.md`, `docs/tasks/carl-v044-install-report-2026-11-30.md`, and `docs/tasks/carl-smoke3-review-2026-11-30.md`.

The owner wants to add a 12 GB RTX 3060 for a dedicated game runner, leaving the installed RTX 3090 Ti for Carl and all local agent work. The observed motherboard has a second physical x16 slot wired at PCIe 2.0 x4. Check case clearance, PSU model and native power leads, exact 3060 board model, and x1 slot occupancy before installation. See `docs/tasks/carl-dedicated-rtx3060-2026-11-30.md`. No hardware or service settings have changed.

## v0.42.0 Carl task gates (2026-11-30)

Carl EPM task v1 jobs now enforce explicit `avoid: [commands]`/`run_command` restrictions and exact owned document paths before tool execution. Task v1 results must have valid unfenced report v2 YAML; invalid results are preserved and the job is marked failed. The v0.41.0 Carl binary is installed for new sessions, and a separate terminal smoke test confirmed the admin-command denial path. See `docs/tasks/carl-job-gates-report-2026-11-30.md`, `carl-v041-install-report-2026-11-30.md`, and `carl-admin-live-2026-11-30.md`. Install v0.42.0 binaries and repeat the EPM smoke task to validate these gates live.

## v0.41.0 Carl interactive context (2026-11-30)

Interactive Carl now loads the private handoff archive's `README.md` and `20-context/handoff-notes.md` into its first system message when the files are present. Bridge jobs and prompt-file sessions do not receive this context. Tests use fixtures and verify the context stays out of audit and performance logs. The installed v0.37.0 Carl and bridge binaries remain in place; this feature needs a new build and a fresh Carl launch. The v0.37.0 installation task and report are in `docs/tasks/`.

## v0.37.0 Carl administrator handoff (2026-11-29)

Interactive Carl can now request one explicitly approved administrative command using the terminal's native `sudo -k` prompt. `--yes` cannot skip this confirmation; bridge jobs and prompt-file sessions cannot use the tool. The password and privileged output stay outside model messages and logs. Fake-sudo tests, Go suite, vet, and formatting pass. A real terminal/password smoke check and installation of the new binaries remain. See `docs/tasks/carl-admin-handoff-2026-11-29.md` and its reports. The Carl knowledge access plan is in `docs/tasks/carl-knowledge-2026-11-29.md`.

## v0.35.2 Spawned Carl logging and EPM smoke (2026-11-29)

The reviewed bridge binary was installed at `~/.local/bin/agent-bridge` after backup and hash verification, without restarting existing services or Carl. A live `--agent carl --role epm` document job produced correlated private `events.jsonl` and `turns.jsonl` records; `carl perf --session JOB_ID` reported one completed turn. The job wrote a report but violated its no-command instruction and missed requested content and final YAML. See `docs/tasks/carl-smoke-review-2026-11-29.md`. Carl needs stronger EPM job enforcement and result validation.

## v0.35.1 Carl binary installation (2026-11-29)

The reviewed v0.35.0 Carl binary was installed at `~/.local/bin/carl` after a backup and hash verification. The existing interactive Carl process was left running; it retains its older binary until relaunched. `carl perf --n 1` on the installed binary returned valid JSON. The bridge sandbox blocked direct installation, so a separate host worker completed it. See the install task and reports in `docs/tasks/`. The `agent-bridge` binary still needs the same update for spawned Carl jobs.

## v0.35.0 Carl performance events (2026-11-29)

Carl now records payload-free lifecycle events for interactive and bridge-job turns in private `carl/events.jsonl`. `carl perf` aggregates recent turns and events by session as JSON without reading the payload-bearing audit log. See `docs/OLLAMA-HARNESS.md` and the task and report in `docs/tasks/`. The new binary still needs installation and a live Carl worker smoke test. Existing interactive Carl processes retain their old binary until relaunched.

## v0.33.1 Carl turn diagnostics (2026-11-29)

Carl now appends private, payload-free turn metrics to `~/.local/state/agent-bridge/carl/turns.jsonl` after each turn. See `docs/OLLAMA-HARNESS.md` for fields and inspection. The existing audit and live monitor continue. The installed Carl process must be relaunched to use this version; it cannot backfill earlier turns. The worker verified formatting, Go tests, and vet. No live Carl process was restarted during integration.

## v0.28.3 Carl identity (2026-11-09)

Carl is a first-class agent identity for interactive snapshots and new bridge jobs. CLI, launcher, and structured spawn requests accept `carl`; `ollama` remains a legacy launch alias. Built-in profile names stay stable, historical Ollama jobs remain readable, and generic local completions and loaded models retain the local provider. The viewer shows Carl in normal, local, and compact views. The Ollama completion API remains separate.

## v0.25.2 (2026-11-06)

The terminal viewer omits idle local agent rows and the synthetic loaded Ollama agent row. It still shows active local work, bridge jobs, and loaded models in VRAM. The empty-activity line now reflects visible agents. Snapshot and latest JSON are unchanged.

## v0.25.1 (2026-11-06)

Bridge snapshot refreshes now durably acknowledge an original usage-limit halt after its explicitly linked `fallback_for` replacement completes. Starting a replacement does not clear the alert; an unrelated completion or recovered quota also leaves it visible. The original halt remains in job history. The viewer continues to render bridge state without changing it.

Update 2026-10-25 (v0.18.0): the packaged service runs `--agent claude --access work`. Claude has its full tool set; Read, Grep and Glob run freely and every other tool call is relayed by the hidden `voice-approval-mcp` permission-prompt server to the daemon's private socket `~/.local/state/agent-bridge/voice/approval.sock`, which speaks a summary and approves only on the exact phrases approve, approved, yes approve or confirm (otherwise deny, 20 s window). Conversation text goes to the private `~/.local/state/agent-bridge/voice/transcript.jsonl`; watch it with `agent-bridge voice-log --follow`. Wake phrases now also match mid-utterance (text after the last occurrence; a bare "agent" stays leading-only). Real `claude -p` smoke runs confirmed deny, allow and no-socket paths; a live microphone approval still needs a user check. The older notes below describe the earlier read-only design.

As of 2026-10-25, `agent-bridge voice` uses the user's Starship analog microphone, local Voxtype transcription, a persistent Codex app-server thread, and local Flite speech. The packaged user service is enabled for the graphical session and listens for **hey agent**. It does not attach to the desktop conversation. The Codex thread runs read-only and declines permission grants; writing through voice requires a separate approval design.

The thread ID is private at `~/.local/state/agent-bridge/voice/thread-id`. Codex stores its own thread history. Temporary WAV files are private and removed. The journal records microphone RMS, trigger and processing stages, and classified errors, without transcripts. A recognized wake phrase plays a short acknowledgement before the Codex turn. Speech output is stereo for the front channels of the default 7.1 sink.

Verified: Go tests and vet pass, `systemd-analyze verify` passes, and a one-shot WAV test transcribed, resumed the persistent Codex thread, and played its reply. The Starship source is unmuted. A live mixer audit found its active capture mux on `Line` despite PipeWire advertising the rear-mic port. Switching `Input Source,0` to `Rear Mic` raised a five-second sample's RMS by 11.1 dB and peak by 17.3 dB. The service now selects that mux at startup. Its `--vad-threshold 0.03` is above observed background readings around 0.007–0.013 and below a clear 0.167 event. A live Codex thread produced a final answer after a trigger, but spoken playback was interrupted during debugging. The new acknowledgement and stereo output still need a user hearing check.

Commands:

```bash
systemctl --user status agent-bridge-voice.service
journalctl --user -u agent-bridge-voice.service -f
systemctl --user disable --now agent-bridge-voice.service
systemctl --user enable --now agent-bridge-voice.service
```

If the source is not capturing speech, inspect `pactl list sources` and set `--source` in the installed user unit, then `systemctl --user daemon-reload` and restart the service. The selected Pulse source is `alsa_input.pci-0000_28_00.4.analog-stereo`, as confirmed by the user. The Brio source produced near-zero levels in the earlier test.

Troubleshooting 2026-10-25: silent replies with "speech playback complete" in the journal meant PipeWire stream-restore had saved `paplay` at 0%; set to 100% while a phrase plays (`pactl set-sink-input-volume <id> 100%`). Whisper "Thanks for watching!" transcripts meant clipping: Starship capture was 100% (+30 dB) plus +20 dB mic boost; now 61% (+12 dB), ambient RMS ~0.002.

Launcher 2026-10-26 (v0.19.0): spool launcher, Claude jobs, roles, profiles and local agents landed (design: docs/LAUNCHER.md, docs/LAUNCHER-PROFILES.md). Verified live: a claude-quick job, and a coordinator→EPM request that the local qwen3-coder dispatcher approved, which created a worktree and ran a Claude EPM job. Not yet done: installing the new binary and enabling `packaging/agent-bridge-launcher.service`; L2 tool-approval socket; local token grains in token-sand; watch scrollback fix (alt screen + scrolling).

2026-10-26 late (Claude EPM, Codex at its 5-hour limit): v0.21.0 Claude coder fallback (`--fallback-for` a usage-halted Codex coder; rule in ~/AGENTS.md), v0.22.0 local-model queue (LOCAL-FEEDBACK milestone A), v0.23.0 proactive backpressure (Codex `provider_limits` in snapshot/watch; coder launches deferred at ≥90% until reset). Verified: full suite twice, -race on the queue, live `provider_limits` 98% → resets 00:46 EDT. Claude coders need single-command Bash (AB-016). Still open: Codex worktrees epm-default, epm-docs, claude-default-code, codex-only, routing (left for Codex to prune); docs/QUEUE-2026-10-27.md items 2–3 (GUP paused, ChatGPT theme needs approval).

## v0.24.0 (2026-10-27, Claude EPM; Codex coders m1c, m1c-baseline, watchfb)
- M1c/G3: Claude EPM write jobs get `Edit(<doc pattern>)` permissions only, `--restricted`, and no Bash. `owns` must be document paths. After the job, a git audit (with a pre-job baseline) marks any non-document change as `violation`.
- AB-016: the bridge prepends Tool rules to Claude coder prompts.
- Watch shows `fallback for <id> (<name>)`, a `↺` marker, and stale provider limits.
- The repo has no Makefile; the gate is `gofmt -l . && go vet ./... && go test ./...`.
- Next: docs/AUTOMATION.md (scripts/timers replacing manual rituals; Q1 auto-prune and Q2 hooks approved).

## v0.28.2 Carl live monitor (2026-11-07)

Interactive Carl now writes private atomic status records on a two-second heartbeat. Snapshot/latest and watch expose phase, model, cwd, usage, tool name, turn/tool counts, and age; conversation and tool payload text stay out of monitor records. Ready, thinking, tool, confirmation, error, cancellation, and exit are tracked. Exited records are omitted and crashed sessions age out after five seconds. Existing idle completion filtering and Ollama/bridge sections remain.

## v0.29.0 message pipe (2026-11-25, Claude EPM; Codex coders bridge-pipe, bridge-pipe-fix)
- `agent-bridge pipe` is a message-only channel for a peer behind an SSH forced command (docs/PIPE.md). Messages never start jobs or approve anything.
- Verified by the coordinator: full suite, vet, race x3, every pipe test alone under umask 0002/0022/0077, and a built-binary smoke run with isolated state and a hostile `SSH_ORIGINAL_COMMAND`.
- First-pass race checks failed here because test state dirs followed the umask; fixed in the second job.
- Accepted limit: successful calls are each audited, so a peer flooding at 120/min can rotate the audit history in a few hours.
- Not done: installing the binary, the onion, the peer key in authorized_keys, and a test over real SSH/mobile data.

## v0.67.0 interactive Carl model preference

Interactive Carl can save a model-picker default in the user's Carl configuration. The explicit model flag takes precedence. The installed picker passed the saved-default and explicit-override checks, and the host Go suite passed. Qwen3.6 27B delivered the required final artifact in a three-model comparison on a 24 GiB RTX 3090 Ti. See the [trial results](benchmarks/carl-ledger/results.md) and [picker configuration](OLLAMA-HARNESS.md).
