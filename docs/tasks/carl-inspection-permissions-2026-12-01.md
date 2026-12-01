# Carl diagnostic permission prompts

Carl was launched without command-line flags and was waiting for terminal confirmation. The latest audit records showed a series of read-only bridge service and job inspections. The ordinary shell tool prompted before each invocation.

The regression check runs the interactive executable with its default permissions and a local model fixture. It proposes the following six inspections followed by a write. The job directory and log are temporary fixtures.

| Inspection | Example |
| --- | --- |
| Bridge service status | `systemctl --user status agent-bridge-monitor` |
| Recent journal entries | `journalctl -u agent-bridge-monitor -n 20` |
| Search service list for a job | `systemctl list-units --all \| grep JOB_ID` |
| Search services by name | `systemctl list-units --type=service \| grep agent-bridge` |
| Read a bridge job log | `tail -n 20 ~/.local/state/agent-bridge/jobs/JOB_ID/events.jsonl` |
| Inspect the job directory | `ls -ld ~/.local/state/agent-bridge/jobs/JOB_ID/` |

The seventh command tries to create a file. Running without a controlling terminal makes a prompt observable as a denial. The previous release requested seven confirmations and denied all seven calls. The fixture also checks that the proposed file was never created.

With v0.57.1, all six inspections ran without a prompt and the log read returned its fixture content. The write requested confirmation and was denied. The host ran the end-to-end check because the worker sandbox blocks local HTTP listeners. The fixture used a simulated model and real executable, tools and approval logic.

Service names can use the short name or the service suffix. Journal and event-log reads accept 1–200 lines. The interactive harness runs recognized inspections through fixed utilities. An ordinary shell command still goes through the usual confirmation path. No additional command-line flag is needed.
The host full Go suite passed in 157.292 seconds. Focused tests, vet, formatting and diff checks also passed.
