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

## Stopping and continuing

`Abort()` requests cancellation. The running call returns after the
provider or tool observes cancellation and the loop finishes recording
results. Both `Prompt` and `Continue` return the last assistant reply and
the run error. A partial reply can still contain text worth displaying.

- Use `Prompt` for a new instruction, including after an interrupted reply.
- Use `ReplaceMessages` to load a conversation. If it ends with a user
  message or a tool result, `Continue(ctx)` asks the model for the next
  reply without adding another prompt.
- `Continue` checks the stored history before the provider prepares its
  request. Empty history and any assistant ending, including `aborted`
  or `error`, return an error without contacting the provider.
- `Reset` clears the history and the last error. Configuration and
  subscriptions survive a reset.

## Build and test

```sh
make check
go test -race ./...
go test -cover ./...
go test -bench=. -benchmem ./agent
```

## What's next

The rest of [Phase 4](https://github.com/argobell/tovi/issues/1) adds
steering messages between turns and follow-ups when the task finishes.
