# 03 — Pure agent loop

## What we built

One provider request can end with a question for a tool. `agent.RunLoop`
runs the tool, adds its result to the conversation and asks the model
again. A turn is one model response plus any tool results it requested.
A run can take several turns.

The caller owns the conversation. Set `LoopConfig.Messages` to the existing
history and pass the new prompts separately. The loop works on its own
slice. It returns only the new messages, including the prompts, in the same
order as `AgentEndEvent.Messages`.

## Try two turns offline

Save this example in a temporary Go file outside the repository. From the
repository root, run `go run /path/to/example.go`. The fake provider scripts
the model's two replies. The loop runs the lookup and builds the second
request.

```go
package main

import (
    "context"
    "encoding/json/jsontext"
    "fmt"

    "github.com/argobell/tovi/agent"
    "github.com/argobell/tovi/ai"
)

type lookup struct{}

func (lookup) Definition() ai.Tool {
    return ai.Tool{
        Name: "lookup", Description: "Look up the build command",
        Parameters: jsontext.Value(`{"type":"object"}`),
    }
}

func (lookup) Execute(ctx context.Context, call ai.ToolCall, update func(agent.ToolResult)) (agent.ToolResult, error) {
    return agent.ToolResult{
        Content: []ai.ToolResultContent{ai.TextContent{Text: "make build"}},
    }, nil
}

func main() {
    call := ai.ToolCall{ID: "a", Name: "lookup", Arguments: jsontext.Value(`{}`)}
    reply := ai.NewAssistantMessage(call)
    reply.StopReason = ai.StopToolUse
    provider := &ai.FakeProvider{Responses: []ai.FakeResponse{
        {Events: []ai.StreamEvent{ai.Start{}, ai.Done{Message: reply}}},
        {Events: []ai.StreamEvent{ai.Start{}, ai.TextDelta{Delta: "Run make build."}, ai.Done{}}},
    }}
    config := agent.LoopConfig{
        Provider: provider,
        Model:    ai.Model{ID: "demo"},
        Tools:    []agent.Tool{lookup{}},
    }
    prompts := []ai.Message{ai.NewUserMessage(ai.TextContent{Text: "How do I build Tovi?"})}
    messages, err := agent.RunLoop(context.Background(), config, prompts, nil)
    if err != nil {
        panic(err)
    }
    for _, m := range messages {
        fmt.Printf("%s %q\n", m.Role(), m.Text())
    }
}
```

The first assistant message contains a tool call, so its visible text is empty.

```text
user "How do I build Tovi?"
assistant ""
toolResult "make build"
assistant "Run make build."
```

For another run, append the returned messages to your history once. Keep
the full messages so the provider can replay thinking and tool calls.

## Following a run

Pass a `func(agent.Event)` as the last argument to receive events synchronously.
Use `nil` if you only need the result. A slow callback pauses the loop.

- The first turn emits message events for each new prompt. Earlier history
  stays in the request.
- During generation, `MessageUpdateEvent.Event` carries the provider delta.
  Read `Message` for the live reply. Copy any data you need before returning
  from the callback.
- Only `ai.Done.Message` supplies the final tool calls. Tools run one at a
  time in message order. Tool names must be unique. Each tool can call
  `update` during `Execute` to report progress. Only its final result becomes
  a message.
- `TurnEndEvent` contains the assistant reply and that turn's tool results.
  After a normal tool batch the loop sends the results back to the model.

## Failures and cancellation

An unknown tool or a result with `IsError` gives the model a chance to
recover. A Go error from a tool or context cancellation ends the run.
The loop returns both the error and the messages produced so far.

Suppose the model requests three tools and the second fails with a Go
error. The loop keeps the first result, records the failure for the second
and marks the third as skipped. All three results emit message events.
Only the first two calls emit tool execution events.

A reply cut short by the token limit ends the run with `StopLength`. Any
calls in that final reply receive error results without running. If the
stream breaks before `Done`, the loop keeps the partial assistant message
marked `error` or `aborted`. Its calls are unconfirmed and receive no results.
The providers skip that message when preparing the next request.

There is no turn limit. Pass a context with a deadline to bound the run.
Tools should honor that context and report progress synchronously before
returning.

## Build and test

```sh
go test -v ./agent -run RunLoop
make check
go test -race ./...
```

The tests run offline. `TestRunLoopChat` uses a local HTTP server to check
that the second request includes the original reasoning, tool call and
matching tool result. It also checks event order and JSON decoding.

## What's next

[Phase 4](https://github.com/argobell/tovi/issues/1) adds a stateful Agent
that owns conversation history, subscriptions and cancellation across runs.
