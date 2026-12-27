# 14d — Agent control

## What we built

You can change direction while Tovi works. **Enter** sends a correction
for the next turn. **Alt+Enter** saves a separate task for later. Both
appear above the editor until the agent takes them.

## Try it

Run `make build` and [configure a provider](../README.md#quick-start).
This example makes live requests with only the read tool enabled.

```sh
./bin/tovi --tools read "Read agent/agent.go and coding/session.go. Explain how a task starts."
```

While Tovi is reading, type `Focus on cancellation.` and press Enter.
Then type `Summarize the result in one sentence.` and press Alt+Enter.

```text
↳ Steer      Focus on cancellation.
↳ Follow-up  Summarize the result in one sentence.
```

The current tool batch finishes first. The agent takes one steering
message per turn, in arrival order. Follow-ups wait until the model
requests no more tools and no steering is waiting. The preview uses up
to four lines. A count on the last line tells you how many more messages
are waiting.

## Interrupt and recover

Press Esc to cancel. You can keep typing while the task stops. Once it
has stopped, choose what to do with messages still in the queue.

| Key | Action |
| --- | --- |
| Enter with an empty editor | Continue queued work in an existing conversation. |
| Alt+Up | Move steering messages, then follow-ups, above the current draft. |
| Ctrl+U with an empty editor | Discard waiting messages. The current task keeps running. |
| Ctrl+/ | Open keyboard help. Press Esc to close it. |

With text in the editor, Ctrl+U deletes back to the start of the line.
On Windows and WSL, Ctrl+Q also queues a follow-up and Alt+Q restores
the queue. Ctrl+J inserts a newline where Shift+Enter is unavailable.

Restoring keeps the full text of folded pastes and separates messages
with a blank line. If you were browsing history, Tovi appends the draft
you had before pressing Up. The cursor lands at the end. Press Enter to
send the combined text as one message. Waiting messages and drafts stay
out of the exit transcript.

## How it works

The [agent](../agent/agent.go) owns both queues. The TUI uses the same
[scheduling rules as RPC](13b-rpc-agent-control.md#how-the-queue-works).
A message that has already entered the conversation cannot be recalled.

The agent and [coding session](../coding/session.go) expose three ways
to access waiting messages.

| Method | Result |
| --- | --- |
| `QueuedMessages()` | Copy both slices for inspection. Treat their messages as read-only. |
| `TakeQueuedMessages()` | Take both queues, including images, and clear them under one lock. |
| `TakeQueuedText()` | Take text in steering then follow-up order. If any message contains an image, return `nil, false` and leave both queues intact. |

Alt+Up uses `TakeQueuedText()`. Checking for images and taking the text
under the same lock prevents a concurrent enqueue from losing an image.
The TUI only shortens the preview.

The session expands prompt templates and skills when a message is queued.
The editor remembers slash commands from each restored message. If you
delete an earlier paragraph and expose one of those commands, the editor
uses `coding.LiteralText` to send it through the session without expanding
it again. A different command still expands normally.

## Build and test

```sh
make check
go test -race -count=1 ./...
go test -count=20 ./tui
go test -count=20 ./agent ./coding ./rpc
```

These checks run offline. Tests pause a tool batch, enqueue both kinds
of input and verify the order in the next model requests. They also
cover immediate cancellation, draft recovery and clearing the queue
during automatic continuation.

## What's next

Phase 15 adds automatic resource discovery and project instructions
from `AGENTS.md`.
