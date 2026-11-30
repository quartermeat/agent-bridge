# Carl administrator handoff live denial check

A fresh interactive Carl v0.41.0 process ran in a separate terminal. I asked it to request the harmless administrative command `true` and said I would deny confirmation. Carl displayed `Allow administrative command?`, the exact quoted command, and `[y/N]`. I entered `n`. Carl reported the denial and returned to its prompt; the process exited normally with `/exit`. No sudo command or password entry occurred.

The private audit recorded one `request_admin_command` call with outcome `error: user denied administrative command` and no EPM violation. `carl perf --session local-harness-gemma4-26b-2974602-1` showed one completed turn, one admin tool call marked as an error, and healthy event/summary sources with zero skipped lines. This verifies the user confirmation and denial path under a real controlling terminal. It does not verify password entry, foreground sudo execution, or a successful privileged operation.
