# Carl host dependency installation follow-up

Owner direction: Carl should try to install dependencies for its tasks, including system-wide packages. A Python virtual environment may be useful but is not required; Carl runs on the host. Privileged installs still require per-command approval through the existing terminal sudo handoff.

Live evidence: in interactive session `local-harness-gpt-oss-20b-3764855-1`, Carl tried `python3 -m pip install pygame`, which failed because the host Python had no pip module. It then tried `sudo apt-get update` through `run_command`, which timed out after 30 seconds because an ordinary command cannot complete the password handoff. The Snake project commit is preserved and was not modified by this follow-up.

Implementation choice: The remaining prompt, direct-sudo guard, one focused test, and documentation were short changes on top of the reviewed delegation worker patch. Direct implementation plus verification was expected to take less time than another isolated job's setup, communication, wait, and review. The owner explicitly authorized this time-based choice.

Behavior: Carl's EPM prompt directs it to inspect existing dependencies, install only what a task needs, prefer a host package when appropriate, use `request_admin_command` without `sudo` for privileged installs, and verify afterward. A direct `sudo` prefix in `run_command` returns a handoff hint before launching a shell. Bridge jobs without a terminal report the need instead of attempting privileged installation. See `docs/CARL-DEPENDENCIES.md`.

Verification: focused harness tests for EPM delegation choice, direct-sudo refusal, administrative handoff, and host audit passed; full `go test ./...` passed in 135.957 seconds; `go vet ./...`, gofmt, and `git diff --check` passed. The direct implementation and one-line version bump were faster than another worker's setup and handoff. Host binary activation is recorded separately in the handoff update.
