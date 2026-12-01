# Carl desktop grid worker report

## Changed files

- `desktop_status.go`: versioned, read-only X11 desktop snapshot; runtime screen/work-area geometry; 4×2 cells; visible-window filtering and occupancy; bounded queries. `carl gui -- PROGRAM [ARG...]` uses the snapshot as a launch preflight, starts argv directly in a detached session, writes private logs, and returns PID/log/preflight JSON.
- `desktop_status_test.go`: fake X11 query coverage for filtering, geometry, occupancy, unavailable status, full-grid refusal, and detached launcher output.
- `main.go`: routes `carl desktop` and `carl gui` before the Ollama harness.
- `local_harness.go`: Carl GUI guidance and command help.
- `docs/OLLAMA-HARNESS.md`, `docs/REFERENCE.md`: command schema, detached launch recipe, and verification procedure.

## Checks

- `gofmt -l desktop_status.go desktop_status_test.go main.go local_harness.go`: pass, no output.
- `GOCACHE=/tmp/carl-grid-go-cache go test -run 'TestDesktop|TestGUILaunch' -count=1 .`: pass.
- `GOCACHE=/tmp/carl-grid-go-cache go vet ./...`: pass.
- `git diff --check`: pass.
- `GOCACHE=/tmp/carl-grid-go-cache go test ./...`: failed in sandbox. Existing tests require Unix/TCP listeners, which return `setsockopt: operation not permitted` and `socket: operation not permitted`. The run also included two new test failures from an earlier source snapshot; the parser was corrected and the focused tests then passed. Host rerun is needed.
- Live `xprop -root ...` on `DISPLAY=:0`: unavailable in sandbox (`unable to open display ':0'`).

## Open

- Coordinator should run `go test ./...` and a live read-only `carl desktop` on the host with X11 access, then inspect the real grid result. This sandbox cannot verify KWin property formats or GUI behavior.
- Sandbox restrictions on Go's default cache and local sockets prevented full verification; using `GOCACHE=/tmp/carl-grid-go-cache` resolved only the cache issue.

No commit made. No user windows or input focus were changed.
