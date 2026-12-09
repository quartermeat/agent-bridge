# Fingerprint-signed job launches

PC admission and phone signing protocol. Owner decision: only job launches need a fingerprint, and one scan authorizes one launch.

## Goal

A job launch that originates on the owner's phone runs on another device (the PC) only when it carries a signature made by a phone key that Android releases after a fingerprint scan. The same check applies whether the request arrives over the restricted SSH message pipe or as an Agent Relay message. Status reads, receipts and acks stay unsigned.

## Trust model

- The private key lives in the Android Keystore through Termux:API (`termux-keystore`). It is non-exportable and needs user authentication to sign.
- The verifier stores only the public key, enrolled once after the owner compares its SHA256 fingerprint on both screens.
- The SSH pipe provides confidentiality and PC identity. The signature provides owner authorization. Neither replaces the other.
- An unsigned, invalid, expired or replayed launch is information only. The verifier never runs it and reports the reason.

## Envelope `launch-auth: v1`

A JSON object:

| Field | Meaning |
| --- | --- |
| `v` | `1` |
| `request_id` | Stable owner request UUID. Retries reuse it. |
| `op_id` | Fresh UUID per signed launch; the replay key. |
| `action` | `start` (the only signed action in v1). |
| `target` | Target device name, for example `pc`. A verifier rejects other targets. |
| `launch_sha256` | Hex SHA-256 of the exact launch payload bytes (the `launch: v1` YAML or task file). |
| `issued_at`, `expires_at` | RFC 3339 UTC. Lifetime at most 10 minutes; verifier allows 2 minutes clock skew. |
| `key_id` | SHA256 fingerprint of the signing public key. |
| `sig` | Base64 signature over the canonical bytes. |

Canonical bytes: the envelope without `sig`, serialized as JSON with keys sorted, no insignificant whitespace, UTF-8. Algorithm: ECDSA P-256 with SHA-256 (what Android Keystore provides), DER signature.

## One scan, one launch

Generate the key with a 5-second user authentication validity window. Prompt with `termux-fingerprint` immediately before signing. The signer signs exactly one envelope per scan and never caches authorization. The key can still be used again during the remaining 5-second window; callers must not treat this as a hardware-enforced one-use policy. An empty or invalid keystore signature fails signing without printing an envelope.

## Verifier rules

1. `key_id` is enrolled and the signature verifies.
2. `target` matches this device; `action` is `start`.
3. Now is within `issued_at - 2m` and `expires_at + 2m`, and lifetime is at most 10 minutes.
4. `launch_sha256` matches the payload actually being launched.
5. `op_id` was never accepted before. Record accepted `op_id`s durably (private file, 0600) for at least 24 hours past expiry.
6. A retry with the same `request_id` and an already-launched job returns that job's ID instead of starting another.

## Commands (agent-bridge)

- `agent-bridge auth enroll` — on the phone, create the keystore key if absent and print the public key (PEM) and its fingerprint.
- `agent-bridge auth trust --pubkey FILE --fingerprint SHA256` — on a verifier, enroll a public key after the owner confirms its fingerprint.
- `agent-bridge auth sign --target T --request-id ID --payload FILE` — trigger the fingerprint prompt and print the envelope.
- `agent-bridge auth verify --envelope FILE --payload FILE` — verify and record; exit 0 only when valid, with a fixed-label reason otherwise.

## Acceptance

- Valid envelope verifies once; the same envelope again fails `replayed`.
- Tampered payload, tampered field, wrong target, unknown key, expired and unsigned inputs each fail with a distinct reason.
- Canonical encoding is stable across runs and independent of input key order.
- Tests use a software P-256 key behind the same signer interface; the live phone check uses Termux:API after the owner installs it.
- Both PC transport adapters use the admission procedure below.

## PC admission (v0.65.0)

Use the entire UTF-8 body of an SSH pipe message or dated Termux-to-PC relay file for this wrapper. JSON escapes decode to the payload’s exact UTF-8 bytes. Preserve trailing newlines. Sign the payload file first and assemble the wrapper without a second text conversion.

```json
{"kind":"phone-launch-v1","envelope":{...},"payload":"Summarize this brief.\n"}
```

```sh
agent-bridge auth sign --target pc --request-id "$request_id" --payload prompt.txt > envelope.json
jq -cn --slurpfile envelope envelope.json --rawfile payload prompt.txt \
  '{kind:"phone-launch-v1",envelope:$envelope[0],payload:$payload}' > message.json
```

The PC accepts one JSON object, up to 64 KiB (16 KiB for the SSH pipe body). The outer object accepts only the exact keys shown. An omitted envelope produces an unsigned receipt. Empty payloads and NUL characters are rejected. The PC verifies the enrolled P-256 signature, fixed target `pc`, action `start`, time window and SHA-256 before creating a claim.

A text payload runs one tool-free Carl EPM turn under the station's `ollama-epm` profile. For a written commission, sign `{"kind":"phone-commission-v1","brief":"Prepare an estimate and requirements for …"}`. The bridge saves the completed Markdown at `auth/requests/<request_uuid>/docs/commission.md`.

### Signed relay and coder requests

Choose one payload and sign its exact bytes using the commands above. For each new launch, generate a fresh request UUID. Keep the envelope and payload together when retrying a delivery.

| Payload | Action |
| --- | --- |
| `{"kind":"relay-reader-v1"}` | Start Carl with read access to recent Termux relay metadata, pending relay intake, and the named phone peer's pending pipe metadata. |
| `{"kind":"carl-epm-coder-v1","task":"fizzbuzz-cli-v1"}` | Start Carl to supervise one Codex worker in a fresh Git repository. The worker builds a FizzBuzz CLI with unit tests. |

For the FizzBuzz run, look for the parent and child IDs in the phone pipe, followed by a running update and a final report. Check the final status, check results and changed files. An admission receipt confirms the PC accepted a launch request. The final report records how the work ended.

These two profiles report to commissioning thread `5e2f8a41-9c3d-4b7e-a6f0-1d8c2b9e7a53`. The `signed_request_id` field identifies the individual launch. The reader reports unavailable data explicitly and keeps message bodies private. The coder uses a new local repository for each launch. The PC checks its source files in a separate networkless environment before sending Carl the results to summarize.

The receipt contains `reason` and, when available, `request_id`, `op_id`, and `job_id`. Success returns `launched`. A valid retry returns `replayed` with the original registry ID. A fresh operation signing the same request, key and payload reuses the same ID. A changed signer or payload for that request yields `request_conflict`. An independent `auth verify` consumes an operation without launching it; it must not be used as a preflight for a real launch.

Both transports share the verifier’s private lock, operation/request claims and durable dispatch receipts. The bridge syncs the deterministic job record before dispatch. A signed retry can resume an interrupted queued job under its original ID while the envelope is valid. The worker uses an exclusive lock and transitions out of queued before executing the prompt. An authenticated expired retry only looks up the prior receipt. A retired dispatched job remains identifiable by its durable receipt. Legacy unsigned commission or worker requests cannot authorize a launch.
