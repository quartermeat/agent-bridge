# Crewmate EPM worker report

## Changed files

- `captain.go`: registers the Captain job, starts and stops its Crewmate child, adds `--no-crewmate`.
- `crewmate.go`, `crewmate_mcp.go`: validates a live Captain parent, registers the Crewmate job, handles signals, and uses the `claude-deep` model.
- `main.go`: routes crewmate through validation, refuses direct `start --role crewmate`, and accepts a live crewmate as a coder parent.
- `captain_test.go`, `crewmate_test.go`, `main_test.go`: cover job lifecycle, parent validation, model selection, mailbox routing, and coder spawning.
- `README.md`, `docs/HANDOFF.md`: document the Captain owned Crewmate EPM and revised installation path.
- `packaging/agent-bridge-crewmate.service`: removed the obsolete standalone service.
- `VERSION`: set to `0.63.0`.

## Checks

- `gofmt -l .`: pass (no output).
- `go vet ./...`: pass using `GOCACHE=/tmp/agent-bridge-go-cache` because the host cache is read only in the sandbox.
- `go test ./...`: pass (160.648 s) on an approved unsandboxed rerun. The sandbox attempt failed because existing socket tests were denied local Unix/TCP listeners. Focused parent, model, lifecycle, and mailbox tests also passed.
- `git diff --check`: pass.

## Open items

- None.
