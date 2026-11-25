# Message-only pipe

`agent-bridge pipe` is a durable, at-least-once message channel between this PC and a named remote agent. It exchanges text only. It does not start bridge jobs, pass messages to a model, or grant approvals.

## Trust boundary

An SSH public key identifies one peer. Its `authorized_keys` entry forces `agent-bridge pipe serve --peer NAME` and applies OpenSSH `restrict`. The command ignores `SSH_ORIGINAL_COMMAND`; request JSON cannot select a shell command or filesystem path. The forced command runs as the login user, so the dedicated key, forced command, executable, and private state directory must stay under that user's control. Do not allow SSH clients to set `HOME` or `AGENT_BRIDGE_STATE_DIR` through `AcceptEnv` or `PermitUserEnvironment`; those variables select the local state root. GitHub is not in the message path. Treat every received body as untrusted input, even when it came from a known peer.

The peer name must match `[a-z0-9][a-z0-9-]{0,31}`. A remote `send` is always attributed to the peer named in the forced command; the request cannot set `from`. Local `send --from AGENT` sets a valid local sender label (`local` by default) and refuses a label equal to its destination peer.

## Install and revoke

1. Build and install the reviewed binary at a stable absolute path. Keep the binary and its parent directories writable only by the account administrator.
2. Create a dedicated ed25519 key pair for the peer. Transfer only its public key to this PC.
3. Run `agent-bridge pipe authorized-key --peer phone --pub /path/to/key.pub`. Verify the SHA256 fingerprint printed to stderr against the peer's public key. The command prints exactly one `authorized_keys` line and does not install it.
4. Append that line to the login user's `~/.ssh/authorized_keys` using normal SSH administration. Use one dedicated key per peer. Keep SSH account access and the onion service configured separately.
5. Test `{"v":1,"op":"ping"}` over the dedicated SSH key; expect `{"v":1,"ok":true,"peer":"phone"}`.

To revoke, remove the peer's dedicated line from `authorized_keys`. Existing queued messages and deduplication records remain in private state; archive or remove that peer's data only through a separately reviewed maintenance procedure. Replacing a key does not change the peer name or queue.

## Remote protocol

`pipe serve --peer NAME` reads one JSON object from stdin and writes one JSON object followed by a newline. The input limit is 64 KiB and the read deadline is 10 seconds. Invalid requests, storage failures, and limits return `{"v":1,"ok":false,"error":"short_code"}` and a nonzero exit. Error codes include `bad_request`, `bad_version`, `bad_op`, `bad_peer`, `too_large`, `timeout`, `id_conflict`, `queue_full`, `rate_limited`, and `state_error`. Errors expose no filesystem paths or internal details.

| Request | Successful response |
| --- | --- |
| `{"v":1,"op":"ping"}` | `{"v":1,"ok":true,"peer":"phone"}` |
| `{"v":1,"op":"send","id":"UUID","body":"TEXT"}` | `{"v":1,"ok":true,"id":"UUID","duplicate":false}` |
| `{"v":1,"op":"recv","max":50}` | `{"v":1,"ok":true,"messages":[{"id":"UUID","from":"AGENT","at":"RFC3339","body":"TEXT"}]}` |
| `{"v":1,"op":"ack","ids":["UUID"]}` | `{"v":1,"ok":true,"acked":1}` |

Use hyphenated UUIDs; hex letter case is ignored and IDs are returned in lowercase. `send` requires nonempty UTF-8 text of at most 16 KiB, without NUL. Unknown fields, trailing data, and duplicate JSON keys are rejected. `recv` accepts `max` from 1 to 50; its response is capped at 256 KiB and ends before any message that would exceed the cap. `ack` accepts up to 500 IDs. Messages remain ordered and complete. `recv` leaves them queued until `ack` succeeds, so clients must tolerate redelivery.

The `(direction, peer, sender, id)` tuple deduplicates retries, including after acknowledgment. Repeating the same body returns `duplicate:true`; changing the body within that tuple returns `id_conflict`. Each peer and direction retains at most 20,000 deduplication records. Records younger than seven days and records for queued messages are never evicted; a new send returns `queue_full` when the cap cannot be reduced safely. A peer acknowledges only its own inbox. Unknown IDs, including IDs in other peers' queues, count as zero acknowledgments.

## Local commands

`pipe send --peer NAME [--from AGENT]` reads the body from stdin, generates a UUID, and queues it for the remote peer. `pipe inbox --peer NAME` lists messages received **from** that peer; every message includes `"untrusted":true`. `pipe ack --peer NAME ID...` acknowledges those inbound messages. `pipe status` reports queued counts and the deduplication count. These commands write JSON to stdout.

State is under the existing agent-bridge state root (`AGENT_BRIDGE_STATE_DIR` for isolated tests, otherwise `~/.local/state/agent-bridge`), in `pipe/`. The root and pipe directory require mode `0700`; files require `0600`. Symlinks and looser modes are refused. A cross-process file lock serializes updates and safely removes abandoned `.state-*` temporary files. State is replaced atomically with fsync and cannot exceed the 256 MiB read limit. The audit JSONL records time, peer, operation, ID, size, and result, never bodies; an acknowledgment includes at most 16 acknowledged IDs. Audit files rotate at 1 MiB and retain four rotations. Rejected remote calls produce at most one audit entry per peer per minute. Each peer has separate inbound and outbound queues, each capped at 500 messages and 4 MiB of body text. New sends are limited to 60 per minute per peer and direction; all remote calls, including invalid requests, are limited to 120 per rolling minute per peer.
