# 04 — Stateful agent

## What we built

In [Phase 3](03-agent-loop.md), the caller supplied the history for every
run. An `agent.Agent` keeps that history between calls. It delegates each
run to the same `RunLoop` and appends one message per `MessageEndEvent`.
This gives subscribers a consistent view of the conversation even when a
run stops midway through a tool batch.

## Try two prompts offline

Save the following program in a temporary Go file outside the repository.
From the repository root, run `go run /path/to/example.go`.

```go
package main

import (
    "context"
    "fmt"

    "github.com/argobell/tovi/agent"
    "github.com/argobell/tovi/ai"
)

func answer(text string) ai.FakeResponse {
    return ai.FakeResponse{Events: []ai.StreamEvent{
        ai.Start{}, ai.TextDelta{Delta: text}, ai.Done{},
    }}
}

func main() {
    provider := &ai.FakeProvider{Responses: []ai.FakeResponse{
        answer("Got it."), answer("Orange."),
    }}
    a := agent.New(agent.Config{
        Provider: provider,
        Model:    ai.Model{ID: "demo"},
    })
    unsubscribe := a.Subscribe(func(event agent.Event) {
        if end, ok := event.(agent.MessageEndEvent); ok {
            fmt.Println(end.Message.Role(), end.Message.Text())
        }
    })
    defer unsubscribe()

    for _, text := range []string{"Remember orange.", "Which color?"} {
        if _, err := a.Prompt(context.Background(), ai.Text(text)); err != nil {
            panic(err)
        }
    }
    fmt.Println("Messages in the second request:", len(provider.Calls[1].Messages))
}
```

```text
user Remember orange.
assistant Got it.
user Which color?
assistant Orange.
Messages in the second request: 3
```

The second request contains the first exchange and the new question.
The final answer brings the history in `a.State().Messages` to four messages.
The fake scripts both answers, so the request length is the useful check.

`Prompt` combines its content blocks into a single user message. With an
image-capable model, pass raw image bytes to `ai.Image` for Base64 encoding.

```go
reply, err := a.Prompt(ctx, ai.Text("What color is this?"), ai.Image(data, "image/png"))
```

## Following a run

`State()` returns a snapshot. During generation, `StreamingMessage` holds
the partial reply. When a tool starts, its ID appears in `PendingToolCalls`
until the matching execution end event. Completed messages stay in
`Messages`. Treat message content as read-only, including content supplied
to `Prompt` and `ReplaceMessages`. Snapshots share completed messages.

The agent updates its state before calling subscribers in registration
order. Callbacks run synchronously outside the agent lock. A callback can
read state, call `Abort` or unsubscribe. Subscription changes take effect
on the next event. Read live event data during the callback. Use `State()`
to keep a partial reply across updates.

Only one run can own an agent at a time. While `IsRunning` is true,
`Prompt`, `Continue`, `Reset` and `ReplaceMessages` return `agent.ErrBusy`.
The agent stays busy through the last `AgentEndEvent` callback.

## Steering and follow-ups

Use `Steer` to change the next step and `FollowUp` to queue another task.
Both accept the same text and image blocks as `Prompt`. You can call them
from a subscriber or another goroutine while the agent runs.

```go
a.Steer(ai.Text("Focus on the failing test."))
a.FollowUp(ai.Text("Summarize the changes."))
```

If the model requested two tools, the loop finishes both before sending
the steering message along with their results. The summary waits until
the model finishes without requesting tools and no steering is waiting.
Each queue keeps arrival order. The loop takes at most one queued message
per turn, including the first turn of a new prompt.

Queueing a message on an idle agent leaves it waiting. `State()` reports
the counts in `PendingSteering` and `PendingFollowUp`. A message leaves
its queue when selected for a turn. It enters history at `MessageEnd`.

For a new prompt, the loop checks steering after the first `TurnStart`.
When continuing from an assistant reply or starting a later turn, the
agent selects queued input before `TurnStart`. Cancelling at that event
still records the selected message and the aborted reply. The message
stays in history and will not be queued again.

Direct callers of `RunLoop` can supply `GetSteeringMessage` and
`GetFollowUpMessage` on `LoopConfig`. Each callback returns one message
or `nil` when its queue is empty. Empty callbacks leave the usual loop
behavior unchanged.

## Stopping and continuing

`Abort()` requests cancellation. The running call returns after the
provider or tool observes cancellation and the loop finishes recording
results. Both `Prompt` and `Continue` return the last assistant reply and
the run error. A partial reply can still contain text worth displaying.
If a tool fails and a subscriber then cancels the run, the caller still
receives the original tool error.

- Cancellation, a run error or a token limit leaves unconsumed messages
  queued. A new `Prompt` still uses those queues. Call `ClearQueues()`
  first to discard pending instructions while keeping the conversation.
- Use `ReplaceMessages` to load a conversation. If it ends with a user
  message or a tool result, `Continue(ctx)` asks the model for the next
  reply without adding another prompt.
- After an assistant reply, `Continue` needs queued input. It takes a
  steering message first, then a follow-up if no steering is waiting.
  With both queues empty it returns an error, even after `aborted` or
  `error`. An empty conversation always needs a first prompt.
- `Reset` and `ReplaceMessages` clear both queues and the last error.
  `Reset` also clears the history. Configuration and subscriptions survive.

## Build and test

```sh
make check
go test -race ./...
go test -cover ./...
go test -bench=. -benchmem ./agent
```

## What's next

[Phase 5](https://github.com/argobell/tovi/issues/1) adds the built-in
coding tools `read`, `write`, `edit` and `bash`.
