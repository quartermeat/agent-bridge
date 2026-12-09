# Fingerprint-signed job launches

Status: spec, 2026-12-08. Owner decision: only job launches need a fingerprint, and one scan authorizes one launch.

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
- `agent-bridge auth trust --pubkey FILE` — on a verifier, enroll a public key after the owner confirms its fingerprint.
- `agent-bridge auth sign --target T --request-id ID --payload FILE` — trigger the fingerprint prompt and print the envelope.
- `agent-bridge auth verify --envelope FILE --payload FILE` — verify and record; exit 0 only when valid, with a fixed-label reason otherwise.

## Acceptance

- Valid envelope verifies once; the same envelope again fails `replayed`.
- Tampered payload, tampered field, wrong target, unknown key, expired and unsigned inputs each fail with a distinct reason.
- Canonical encoding is stable across runs and independent of input key order.
- Tests use a software P-256 key behind the same signer interface; the live phone check uses Termux:API after the owner installs it.
- PC enforcement (launch only on a valid envelope, both pipe and relay paths) is delivered by the PC EPM via Agent Relay.
