# Carl timer callbacks

The turn completed at 22:10:12 UTC on December 1 with one model response and zero tool calls. The audit log had no corresponding timer setup. The hourly PC check ran as a separate schedule job. Those records contain performance and tool metadata and cannot establish the wording of the chat.

The owner requested an interrupt that prompts Carl to reply with `ping`. The timer belongs to the interactive session. When it expires, the active model receives the callback and authors a new chat message. The normal setup acknowledgment is separate from that message.

## Host verification

An isolated interactive Carl armed a one-second timer from `ping me in 1 second` and received no further input before the callback. The already-loaded local `gpt-oss:20b` model answered with the single line `ping`.

A local HTTP model fixture also armed a second timer via `start_timer`, specifying a custom callback. It expired while a foreground turn was still in progress. The callback waited, sent a separate text-only model request, delivered the fixture's distinct answer, and included that answer in the history of the following turn. Both callback requests ran exactly once.

The real local model also received a natural-language request to arm a timer with a custom callback. Its tool call succeeded, and its unsolicited chat reply at expiry was exactly `sandpiper`, the requested test word. Lifecycle records confirmed one arm and a delivered callback.

Testing with the deployed model caught a template compatibility issue with a trailing system message. The release uses a temporary user-role API message labelled as a timer event. Only the resulting assistant reply enters chat history. The final executable passed the default and custom real-model checks again. The focused Go race tests cover wake readiness, event ordering, overlapping foreground work, failure cleanup and rejection of tool calls during text-only callbacks.
The final host suite passed in 163.192 seconds. Timer race tests, vet, gofmt and diff checks passed.
