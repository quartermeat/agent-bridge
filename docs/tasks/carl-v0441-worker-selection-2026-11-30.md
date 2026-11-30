# Carl version task cost and bridge stop issue

Job `20261130T223229-3220369` was a Carl `coder` task v1 to change only `VERSION` from `0.44.0` to `0.44.1` and write a report. It made seven or more model requests, attempted six tool calls including an unsuccessful `spawn_agent`, and made no file change. `carl perf` before stop showed 16,774 input and 8,779 output tokens; `agent-bridge show` after stop reported 32,066 input and 9,836 output tokens. This is excessive for a one-line edit. Avoid using this local model/profile for bounded code or version edits until task following and token efficiency improve. Use it for document EPM review only when the four-minute, 33k/2.3k token smoke cost is acceptable.

The coordinator attempted `agent-bridge stop 20261130T223229-3220369`, which returned `job process is no longer running` while `show` still said `running`, PID 3220500 existed, and its user systemd unit was active. `systemctl --user stop agent-bridge-20261130T223229-3220369.service` stopped it and `show` changed to `lost`. This is a bridge stop/reconciliation defect, with `show` and systemd state as evidence. The central issue log still needs an AB entry.

The task had no partial work to preserve. Its failed attempt must not be merged. A fresh Codex worker can prepare the patch version; if it hits a usage limit, use the specified Claude coding fallback.
