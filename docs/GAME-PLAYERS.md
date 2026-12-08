# One game-player stack for StarRupture and Factorio

Owner directive (2026-11-30): the StarRupture crewmate/explorer work and the
Factorio Crew/victory work must be reused across both games and merged over time
into one stack. The current goal is to beat Factorio Space Age. StarRupture
progress continues on the same stack.

This is a convergence plan, not a rewrite. Both games keep working at every step.

## Same idea, two implementations today

| Role | StarRupture (`~/work/agent-bridge`) | Factorio (`~/work/factorio-crewmate`) |
| --- | --- | --- |
| In-game body and sensors | UE4SS Crewmate mod, file mailbox | Crew Lua mod, remote API over RCON (`crewmate call`) |
| Read tools | `game_state`, `player_state`, `objectives`, `nearby`, `ore_scan` … (`crewmate_mcp.go`) | `status`, `plan_status`, `job_status`, `recipes`, `research` (`bridge/mcp.go`) |
| Scripted autonomy | `explorer` loop, routines, quest policy table (`explorer*.go`) | campaign runner milestones + JSON directives / Lua plans |
| Objective source | HUD quest title (`objectives`) | milestone table, tech tree, victory probe |
| Stall detection | watch triggers: `routine_failing`, `no_progress`, `quest_stalled`, `death` | runner 15-min milestone timeout; EPM `blocked-*` phases |
| LLM decision maker | `captain` (Claude with bounded tools), crewmate `--watch` turns | `factorio-victory-epm` (tool-free Claude → validated typed action) |
| Fixing missing capability | by hand | EPM delegates fixed gaps to supervised Codex workers |
| Chat companion | `crewmate` channel (Claude session, angel mode) | bridge chat (`chat.go`, gpt-oss default) |
| Memory | Captain notes file (`game_notes`), `map.jsonl`, `routines.jsonl` | EPM `status.json`/`events.jsonl`, plan logs |
| Game process + display | `game-supervisor`, display `:2`, VNC 5902 | `campaign.sh`, `factorio-view.py` Xvfb `:3`, VNC 5903 |

## Owner decisions (2026-11-30)

- **Crewmate is the one game-agnostic agent.** Explorer is a *subrole* of
  crewmate, not a separate entity. In StarRupture today they are two programs
  driving one character; they become one crewmate with an explorer mode.
- **Game plugin layer.** Everything game-specific (mailbox vs RCON, quest HUD vs
  tech tree, routines, entity names) lives in a per-game plugin. Crewmate,
  explorer, supervision, memory and delegation never import game code.
- **Shared chest.** When roles hand off (for example, crewmate empties its
  inventory so explorer can pick items up and use them), they do it through a
  designated shared container. This is a core concept with a per-game plugin
  implementation (Factorio: a chest Crew places and remembers; StarRupture: a
  storage container near the lander). Script it early, because every handoff
  and recovery path uses it.
- **Camera follows the crewmate** in each game's live view.

## Owner decisions (2026-12-07): Captain, Explorer, Crewmate EPM

These supersede the 2026-11-30 bullet that made Explorer a subrole of
Crewmate. The trigger was the Factorio run: biters destroyed the power plant on
Dec 6, the local pilots kept hand-feeding unpowered machines, and nobody
escalated for a day.

| Role | Is | Owns | Does not |
| --- | --- | --- | --- |
| **Explorer** | Scripted, deterministic player per game | Routine play, cheap and fast | Call an LLM |
| **Captain** | The LLM plugin that controls the game | Making Explorer good enough to solve the problem. Its output is knowledge: `.md` playbooks/notes and database updates (routines, map, ledger, policy tables) that Explorer runs from | Grind chores by hand as a substitute for teaching Explorer |
| **Crewmate EPM** | New EPM role, Claude Opus (`claude-deep`), fixed | Answers the owner about game state; turns owner intent into direction for Captain; escalates blockers; spawns and reviews coding workers for plugin/Explorer gaps | Exist without a Captain |

Rules:

- **Only Captain spawns a Crewmate EPM.** The bridge refuses role `crewmate`
  unless `spawned_by` is a live Captain job. No session promotes itself.
- **One shared role for both games.** Game specifics stay in the per-game
  plugin.
- **Model is fixed** to `claude-deep`; Captain cannot downgrade it. If Claude has
  no capacity, the role waits and reports; it does not fall back silently.
- **Replaces today's crewmate slot:** the StarRupture `agent-bridge crewmate`
  channel and the Factorio Mate/chat companion. Captain's `ask_crewmate` routes
  to it.
- **It is an EPM** under `~/AGENTS.md`: coding workers via the normal task and
  report specs; Captain decides what Explorer adopts.
- **Loop:** owner ⇄ Crewmate EPM → Captain → `.md` + database → Explorer → game.
  Explorer failures flow back up as Captain gaps; gaps Captain cannot close
  with knowledge become Crewmate EPM coding jobs.

## Target shape

One `agent-bridge` game layer with a small adapter per game:

```
adapter (per game)            shared core (agent-bridge)
------------------            --------------------------
Observe() -> JSON state       supervisor loop: scripted first, LLM when stalled
Objectives() -> []objective   typed action allowlist + validation + dedupe
Actions: typed, allowlisted   pending-action ledger (prepared/accepted/uncertain)
Routines: named, scripted     stall triggers (no progress, repeated failure, death)
Evidence probes               Claude decision (tool-free, JSON) + Captain mode
                              gap delegation to Codex workers + host integration
                              notes/ledger, status.json, events.jsonl
                              display/viewer cell management (carl, VNC)
```

Rules: adapters never expose arbitrary code or console text to a model; every
action is typed and validated; scripted routines run before any LLM call; the
LLM is called on stalls and objective changes, not every tick.

## Phases

1. **P0, now.** Factorio progress continues on its own stack. Record shared
   conventions: notes line format, trigger names, report v2, `host-gaps`.
   Define the plugin interface (observe, objectives, typed actions, routines,
   evidence, shared chest, camera) as a Go interface in agent-bridge, with no
   behaviour change yet. Add the shared chest to the Factorio mod first.
2. **P1, move the decision core.** Move `factorio-victory-epm`'s generic parts
   (pending-action ledger, backoff, decision validation, worker delegation,
   integration ack, host-gaps) into `agent-bridge` as `agent-bridge game-epm
   --game factorio`. Factorio-specific observation, probe and gap specs become
   the first adapter. The factorio-crewmate repo keeps the mod and RCON bridge.
3. **P2, share stall triggers.** Port the explorer watch triggers into the core,
   and feed the Factorio runner and plan state through them. Factorio then gets
   `routine_failing`/`no_progress`/`quest_stalled` (milestone stalled) for free,
   and StarRupture gets typed EPM decisions and gap delegation.
4. **P3, StarRupture adapter.** Wrap the mailbox/control socket as the second
   adapter (`--game starrupture`). Explorer routines and the quest policy table
   become that adapter's routines and objective map; Captain becomes the core's
   tool-using decision mode.
5. **P4, one chat companion and one viewer path.** The crewmate channel serves
   both games through the adapter read tools. `game-supervisor` and
   `factorio-view.py` share one display/viewer manager.
6. **P5, retire duplicates** once both games run on the shared core with tests.

Each phase is a normal coding-worker job with owned paths, checks and report v2,
integrated and versioned by the EPM.

## Status

- 2026-11-30: plan written. Factorio campaign live with victory EPM v0.16.3;
  workers active on power (G1), research queue (G3) and spike S1.
