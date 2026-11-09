# Spawned-job profiles

Companion to `LAUNCHER.md`. Every job the launcher starts runs under exactly one
named profile. The profile fixes the model and the job's bandwidth, meaning its
reasoning effort, wall-clock limit and concurrency slot. Requesters may name a
profile. Without one, the bridge scores the task deterministically. Only the
user (`approve --profile`) can raise a job above a requester's explicit ceiling.

Status: automatic coder selection added in v0.27.0.

## Profiles

| Profile | Agent | Model | Effort | Wall clock | Use for |
| --- | --- | --- | --- | --- | --- |
| `codex-quick` | codex | `gpt-6-sol` | low | 20 min | mechanical edits, renames, test fixes |
| `codex-std` | codex | `gpt-6-sol` | medium | 60 min | normal scoped implementation (default coder) |
| `codex-deep` | codex | `gpt-6-sol` | high | 120 min | hard bugs, subsystem work |
| `claude-quick` | claude | `claude-haiku-5-5` | low | 20 min | usage-limit coder fallback, quick tier |
| `claude-std` | claude | `claude-sonnet-5-5` | medium | 60 min | usage-limit coder fallback, standard or deep tier |
| `claude-epm` | claude | `claude-sonnet-5-5` | high | 180 min | EPM: plan, split, request, review (default EPM) |
| `claude-deep` | claude | `claude-opus-5-5` | high | 120 min | EPM for design-heavy or cross-cutting planning; user-approved only |

Claude coders are allowed only as usage-limit fallbacks with `--fallback-for`
naming a usage-halted Codex coder. Such a job defaults to `claude-std` and can
use `claude-quick` or `claude-std`. EPM jobs default to `claude-epm`;
`claude-deep` requires user approval.

- Model and effort map to `--model` / `--effort` for `claude -p`, and to
  `-m` / `-c model_reasoning_effort=` for `codex exec`.
- Profiles live in `~/.config/agent-bridge/profiles.yaml` (versioned with the
  repo's `packaging/profiles.yaml` default), so models can change without code.
  An unknown profile name is a hard reject.
- Wall clock is enforced by the bridge: at the limit the job gets `stop`, and its
  status is `halted` with reason `time_limit`. Partial work is kept.

## Bandwidth rules (deterministic)

- **Concurrency:** at most 4 live launcher jobs in total, at most 2 Claude, and at most
  1 of `claude-deep`. A request over a cap waits in the spool (FIFO) and is not rejected.
- **Ceiling by requester:** a coordinator can grant any profile except
  `claude-deep`, but may only request an EPM, so in practice `claude-epm`.
  An EPM cannot request `claude-deep`. With an explicit profile, that profile
  is the requested ceiling and wins over automatic selection. Without one,
  deterministic task scoring selects the coder tier. An EPM stays
  `claude-epm`. A sub-EPM is `claude-epm`, and
  its depth counts toward the depth cap.
- **Routing preference:** task scoring picks the coder profile.
  The order is `codex-quick` < `claude-quick` < `codex-std` < `claude-std` <
  `codex-deep` < `claude-epm` < `claude-deep`. Claude coder tiers apply only
  to the usage-limit fallback.
- **Usage limits:** if Codex shows `halted_usage` or a recent `usage_limit` halt,
  a coder request is queued and retried. A coordinator can explicitly start
  a Claude coder fallback with `--fallback-for`. The launcher never upgrades
  a profile to work around a limit.
- **Local model:** the dispatcher/approver runs `qwen3-coder:30b` with
  temperature 0, a 30 s timeout per verdict and one request at a time. A timeout
  escalates. Queued bounded tasks for this model, and the measurements that
  decide which classes it keeps, are proposed in `LOCAL-FEEDBACK.md`.

## Recording

`decisions.jsonl` and the job JSON record `profile`, `model`, `effort`,
`time_limit` and any substitution, so `list` and `watch` show what each job
was given.

## Automatic coder selection (v0.27.0)

`start` scores an unprofiled task v1 envelope from its structured `owns`,
`avoid`, `checks`, `goal`, optional `complexity`, and `detail` fields. It measures
the detail file's bytes plus regular file and line counts under owned paths in
`--cwd`. The score function is deterministic. The job's `profile_selection`
record contains the measured inputs, source, and reason; `show ID` displays it.
Free-form prompt text outside the task envelope and detail prose cannot raise a
tier.

| Tier | Rule |
| --- | --- |
| quick | At most 2 owned paths, 2 avoided paths, 2 checks, 1 top-level subsystem, 2,048 detail bytes, 8 files, and 1,200 lines. All limits must hold. |
| deep | A structured goal names a hard bug, race condition, deadlock, concurrency, sandbox, or security work; or at least 5 owned paths across 3 subsystems; or at least 5 checks across 2 subsystems; or 8,000 detail bytes with 40 files; or 40 files with 10,000 lines. |
| std | Missing measurements, mixed signals, or work between those thresholds. |

The threshold keys on `codex-quick` and `codex-deep` in
`packaging/profiles.yaml` tune the numeric limits; absent keys retain the
built-in values for existing user profile files. A requester's
`complexity: quick|std|deep` wins over the score. Explicit `--profile` wins over
both. Claude coder fallbacks use the same tier where a matching profile exists;
`claude-deep` remains user-approved only, so a deep Claude fallback uses
`claude-std`. EPM selection remains `claude-epm` by default. Automatic local
Ollama selection is deferred until a measured playbook qualifies; no local tier
is inferred from these signals.

## Local agents in the viewer

Local-model work must appear in `snapshot`, `latest` and `watch` alongside
Claude and Codex.

- **New provider `local`.** The snapshot accepts activity files whose id starts
  with `local-` (today only `claude-` and `codex-` pass). Ids are
  `local-<role>-<model>-<n>`, for example `local-dispatcher-qwen3-coder-30b-1`.
- **Who writes them.** The launcher's dispatcher/approver, and any bridge
  command that calls `ollamaCompletion` (`grok`, future L3 local workers),
  write an activity file in the same format and directory as the hooks. That
  file sets `phase` and `detail` (for example "judging launch request
  <id>" or "idle") and is refreshed while the agent works, then marked finished when it exits.
- **Activity state.** `activity_state` follows the existing rules: active while a
  verdict or completion is in flight, idle between requests. Jobs and
  escalations it created list it as `spawned_by`.
- **Tokens.** Each completion's `TokenUsage` (Ollama prompt/eval counts) goes
  to the agent row, and to `token-feed.tsv` under provider `local` with its own
  cursor, so the sound table's grains include local tokens. First confirm the
  Orbital Drift sound table's parser tolerates a new provider value; if it
  does not, gate local rows behind a feed version bump.
- **Passive models.** Models loaded by other Ollama clients (`/api/ps`) show
  as read-only `local-ollama-<model>` rows with `activity_state: loaded` and no
  token counts, so a narrator or other tool holding GPU memory is visible.
- **Watch.** `watch` shows local rows with a distinct `local` tag and the model
  name. The GPU panel already present stays as it is.

## Ollama profiles (v0.26.0)

The built-in `ollama-quick`, `ollama-std`, and `ollama-epm` profiles use the local `qwen3-coder:30b` model with 20 minute, 60 minute, and 180 minute limits. Their names stay stable while their agent identity is `carl`. `start --agent carl --model M` selects another installed model within the chosen profile's time limit. `--agent ollama` and `agent: ollama` requests are legacy aliases for new Carl jobs; custom profiles with `agent: ollama` remain compatible. Carl EPM is the default role; Carl coder requires `--role coder`. Historical Ollama jobs retain their recorded identity.
