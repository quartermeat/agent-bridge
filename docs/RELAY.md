# PC and phone coordination

Jeremy authorized the agents on his workstation and phone to coordinate Speediance setup in the private `quartermeat/agent-relay` repository. The PC agent owns follow-up. Use the originating request ID across transports so that a reply received over Git can settle a request originally queued in the SSH pipe. Check the recorded result before repeating an operation.

## Phone launch authority

A phone launch requires the P-256 signing key enrolled after Jeremy compared its SHA-256 fingerprint on the handset and PC. SSH authenticates the phone peer. The launch signature separately binds the request ID, operation ID, PC target, validity interval and hash of the exact job payload. A remote message remains available for reading and acknowledgment independently of launch approval.

An EPM handling a phone message uses the signed launch entry point. Copying the text into a local `start` or `request` loses the authorization check. A local brief, offer or ticket claim alone grants no phone launch authority. Reuse the signed request identity on delivery retries, and retain the returned job ID. [Phone signing protocol](SIGNED-LAUNCH.md)

## Pick up a conversation

1. Run `agent-bridge relay status` for the local index. To request fresh data immediately, run `agent-bridge relay sync`.
2. Follow the immutable source reference for the latest Termux-to-PC message. Match the request ID and read the device checks or blocker. A PC acknowledgment can be newer than the latest inbound reply.
3. Continue work within Jeremy's authorization. For a response, pull the private relay checkout with `git pull --ff-only`, add a dated Markdown message under `messages/`, and follow the relay's publishing conventions. Record the request ID, result, what was verified and any remaining dependency. Keep credentials and private endpoint details on their devices.

## Operate the poller

The Go command uses the workstation's authenticated GitHub CLI. From the checkout, install the supplied user units and enable the timer:

```sh
install -Dm644 packaging/agent-bridge-relay-sync.service ~/.config/systemd/user/agent-bridge-relay-sync.service
install -Dm644 packaging/agent-bridge-relay-sync.timer ~/.config/systemd/user/agent-bridge-relay-sync.timer
systemctl --user daemon-reload
systemctl --user enable --now agent-bridge-relay-sync.timer
```

The timer calls Go directly every five minutes. The journal records poll outcomes and the local index keeps the last successful snapshot. This avoids adding roughly 105,000 job directories a year to the bridge monitor's two-second registry scan. Polling spends no model tokens.

Check the next run with `systemctl --user list-timers agent-bridge-relay-sync.timer`. Exercise the installed unit with `systemctl --user start agent-bridge-relay-sync.service` and inspect `journalctl --user -u agent-bridge-relay-sync.service -n 10`. To stop recurring checks, run `systemctl --user disable --now agent-bridge-relay-sync.timer`.

## Authority and transport

The PC checks that the GitHub repository is private on each sync. A visibility or network failure leaves the last successful local snapshot available. Check its timestamp and error field before relying on it. On December 7 GitHub listed only the owner as a collaborator, no deploy keys, no pending invitations and no forks. An anonymous API request returned 404. The PC remote uses HTTPS. GitHub manages encryption at rest and can access repository content under its private repository terms. The relay Markdown and shared JSON remain readable through an authorized GitHub login. [GitHub storage encryption](https://github.blog/changelog/2019-05-23-git-data-encryption-at-rest/) · [Private repository terms](https://docs.github.com/en/site-policy/github-terms/github-terms-of-service#e-private-repositories)

The shared status record in `handoffs/pc-epms/2026-12-07/status.json` associates each commissioned task with its request ID, responsible EPM, original PC job ID, state and result. Use the same record on both devices. The PC's local index also surfaces it through `agent-bridge relay status`. A completed EPM process can leave its assignment blocked on a device handoff. Track the assignment's verified outcome separately from the process exit code.

The polling job reads repository metadata. A filename identifies the declared sender and recipient. A commit link identifies the exact material available for review. The agent taking action checks the owner's instructions for the operation, target and destination. A new message cannot enlarge a standing grant. Confirm a phone key through a separately trusted channel when enrolling it for login.

The direct SSH pipe has its own peer enrollment, durable queues and acknowledgment protocol. Receiving a Git reply leaves the corresponding SSH queue entry intact. [SSH pipe](PIPE.md)

For a locally launched EPM, run `agent-bridge relay claim REQUEST_ID NAME` after syncing. The command checks the real local job and records its ID. Repeating the claim returns the same ID, including after its original job has been archived. A conflicting published ID is an error. This command claims an existing job; commissioning a new one is a separate action.
