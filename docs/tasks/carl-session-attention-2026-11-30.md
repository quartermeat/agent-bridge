# Hourly PC checks and agent session supervision

The owner keeps interactive Carl running as an EPM and wants him to notice when another agent needs attention. The installed systemd user timer already samples host health on the hour. During investigation the 23:00 EST run on November 30 was healthy. The timer wrote a record and completed its bridge job. Interactive Carl previously had no automatic delivery of that record or bridge session changes.

The existing bridge monitor publishes session and job state every two seconds. A session marked ready is waiting for new work. Carl should distinguish that from a blocked job, an error, or a request for human approval. An idle desktop should consume no inference tokens just to reconfirm healthy state.

During investigation, the old context-limit halt on job `20261129T212358-2538182` was checked against the accepted replacement in v0.41.0. The coordinator then acknowledged the superseded alert. The separate queued observability fallback `20261129T205240-2359506` had no recorded worker PID. Queue age alone is insufficient evidence to rerun it.

The [systems check](../CARL-SYSTEM-CHECK.md) describes the probes, local timer, and inspection commands.

## Verification

- A synthetic Claude session moved from ready to approval required in an isolated interactive Carl process. Across three real one-minute polling intervals, Carl printed the session ID, recorded one opening event, and made zero model requests. The terminal accepted `/exit` after the alert.
- The installed Ollama backend, `gpt-oss:20b`, answered an ordinary question with the exact randomly generated ID of a session awaiting approval in an isolated fixture. It made zero tool calls. Its model template reads the initial system message, so Carl attaches the current report to that message for the request. Stored chat history retains the original system message.
- On the host, the attention command reported a healthy hourly check and flagged the old queued observability fallback. Its systemd unit is absent and its recorded main PID is zero. The original observability changes landed in v0.35.0. Replaying that historical job would duplicate accepted work.
- An approval signal is a request for the owner to make a decision in the originating session. Ordinary ready sessions stay available for new work. A session can miss a short-lived state change between polls. A bridge or model running without an interactive Carl prompt does not provide this idle supervision.
- The final host run of `go test ./...` passed in 154.651 seconds. Targeted attention tests, `go vet ./...`, formatting, and diff checks passed.
