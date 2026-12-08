Role: coding worker

# Task: Crewmate EPM role, spawnable only by Captain (phase 1)

Design source: `docs/GAME-PLAYERS.md`, section "Owner decisions (2026-12-07)". Read it first, plus `README.md` sections "Crewmate channel (StarRupture)" and "Captain (StarRupture autoplay)".

## Goal

Make the crewmate a bridge-registered EPM role (`crewmate`) that only a live Captain can start, always on the `claude-deep` model, and have Captain start it so `ask_crewmate` reaches it.

## Requirements

1. **Captain registers itself.** `agent-bridge captain` writes a job record for its lifetime (agent `claude`, role `captain`, status `running`, `WorkerPID`/`WorkerStart` of the captain process) and marks it completed/failed on exit (including SIGTERM). Reuse the existing `Job`, `writeJob`, `alive` machinery in `main.go`. It must show in `agent-bridge list`.
2. **New role `crewmate`.**
   - `agent-bridge crewmate` refuses to run unless given a live Captain parent: `--parent-job ID` or env `AGENT_BRIDGE_CAPTAIN_JOB`. "Live" = job exists, role `captain`, status `running`, and `alive(WorkerPID, WorkerStart)`. Error text must say only a running Captain can start a Crewmate EPM.
   - It registers its own job record: role `crewmate`, `spawned_by` the captain job id, `profile` `claude-deep`.
   - Its Claude invocations use the `claude-deep` profile's model (read from `profiles.go`; do not hard-code a different model). No flag may downgrade it.
   - `agent-bridge start --role crewmate` is refused with a message pointing to Captain (Captain is the only spawn path).
3. **Captain starts its Crewmate EPM.** On start, Captain launches `agent-bridge crewmate` as a child with the same mailbox/notes, `AGENT_BRIDGE_CAPTAIN_JOB` set, and stops it on exit. Add `--no-crewmate` to skip (for tests and when the old flow is wanted). `ask_crewmate` keeps using the mailbox; verify it reaches the child.
4. **Crewmate is an EPM for spawning.** In `start`, a `--parent-job` that is a running `crewmate` job is accepted as a parent the same way a running `epm` job is (so it can spawn coder jobs).
5. **Packaging/docs.** `packaging/agent-bridge-crewmate.service` would now fail standalone: update it (or the README install steps) so the crewmate is not installed as an independent service; document the new rule in `README.md` (Crewmate and Captain sections) and add a line to `docs/HANDOFF.md`.

## Constraints

- Owned paths: `captain*.go`, `crewmate*.go`, `main.go`, `main_test.go`, `profiles.go` (read-only unless strictly needed), `packaging/agent-bridge-crewmate.service`, `README.md`, `docs/HANDOFF.md`, `VERSION`.
- Avoid: everything else, especially `local_harness.go`, `explorer*.go`, `docs/GAME-PLAYERS.md`.
- No network calls or real Claude/game runs in tests; use the existing fakes/hermetic test patterns (`hermetic_test.go`).
- Keep existing Captain/crewmate behaviour otherwise unchanged.
- Set `VERSION` to `0.63.0`. Do not commit.

## Acceptance

- Tests cover: crewmate refused with no parent, with a non-captain parent, with a dead captain; accepted with a live captain; `start --role crewmate` refused; crewmate job accepted as coder parent; captain job record lifecycle; crewmate uses `claude-deep` model.
- `gofmt -l .` prints nothing; `go vet ./...` and `go test ./...` pass.

## Checks

```
gofmt -l .
go vet ./...
go test ./...
```

## Report spec

Final message is exactly this YAML (50 words or fewer, no prose):

```yaml
report: v2
status: done | partial | blocked | failed
summary: one sentence
checks: pass | fail | partial | none
detail: /absolute/path/to/report.md
```

Write `detail` to `/home/quartermeat/worktrees/agent-bridge-crewmate-epm/docs/tasks/crewmate-epm-report.md`: changed files, each check command and result, open items.
