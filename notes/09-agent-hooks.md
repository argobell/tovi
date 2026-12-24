# 09 — Agent hooks

## What we built

Use `Subscribe` to observe a run. Use `agent.Hooks` to block a tool call,
change its result or decide whether the model should take another turn.
Set `Hooks` on `agent.LoopConfig`, `agent.Config` or `coding.Config`.
Each callback is optional and runs synchronously with the run's context.

## Try it offline

Save this program outside the repository and run `go run /path/to/example.go`
from the repository root. A fake provider requests a real read of `go.mod`.
The hooks allow reads, keep just the first line and stop before a second
model request.

```go
package main

import (
    "context"
    "errors"
    "fmt"
    "strings"

    "github.com/argobell/tovi/agent"
    "github.com/argobell/tovi/ai"
    "github.com/argobell/tovi/coding"
)

func main() {
    call := ai.ToolCall{ID: "a", Name: "read", Arguments: []byte(`{"path":"go.mod"}`)}
    reply := ai.NewAssistantMessage(call)
    reply.StopReason = ai.StopToolUse
    provider := &ai.FakeProvider{Responses: []ai.FakeResponse{
        {Events: []ai.StreamEvent{ai.Start{}, ai.Done{Message: reply}}},
    }}
    hooks := agent.Hooks{
        BeforeToolCall: func(ctx context.Context, call ai.ToolCall) error {
            if call.Name != "read" {
                return errors.New("only read is allowed")
            }
            return nil
        },
        AfterToolCall: func(ctx context.Context, call ai.ToolCall, result agent.ToolResult) (agent.ToolResult, error) {
            if !result.IsError {
                line, _, _ := strings.Cut(result.Text(), "\n")
                result.Content = []ai.ToolResultContent{ai.Text(line)}
            }
            return result, nil
        },
        FinishTurn: func(ctx context.Context, turn agent.Turn) (agent.TurnDecision, error) {
            for _, result := range turn.ToolResults {
                fmt.Println(result.Text())
            }
            return agent.TurnStop, nil
        },
    }
    s, err := coding.NewAgentSession(coding.Config{
        Provider: provider, Model: ai.Model{ID: "demo"}, Hooks: hooks,
    })
    if err != nil {
        panic(err)
    }
    if _, err := s.Prompt(context.Background(), ai.Text("Which module is this?")); err != nil {
        panic(err)
    }
    fmt.Println("Requests", len(provider.Calls))
}
```

```text
module github.com/argobell/tovi
Requests 1
```

## Tool calls

`BeforeToolCall` runs after `ToolExecutionStart` for a known tool. It sees
the raw arguments before the tool decodes them. Return an error to skip
execution and give the model the reason.

`AfterToolCall` receives the result of `Execute`, including a result with
`IsError` set. Return the full result to use for `ToolExecutionEnd`, message
history, session storage and the next request. Progress events have already
been sent. Blocked, unknown and skipped calls bypass this hook.

An error from either tool hook becomes an error result and the remaining
calls can run. The model can see the error text. A Go error from `Execute`
ends the run and bypasses `AfterToolCall`. Hooks that wait for input should
respect context cancellation.

## Turn decisions

`FinishTurn` runs after the last `MessageEnd` of each turn and before
`TurnEnd`. It sees the assistant `Message`, this turn's `ToolResults`, the
full `Messages` history and the `NewMessages` added since this run started.
Treat the messages and tool arguments as read-only.

| Decision | Effect |
| --- | --- |
| `TurnDefault` | Follow the usual tool and queue scheduling rules. |
| `TurnStop` | End this run and leave unconsumed messages queued. |
| `TurnContinue` | Ensure one more request. A request triggered by tools, steering or follow-up already counts. |

With no pending input, `TurnContinue` reuses the current conversation.
Returning it every turn keeps the loop running. A failed, cancelled or
truncated turn still calls `FinishTurn` and cannot be continued by it.
Returning an error from `FinishTurn` ends the run.

## Build and test

```sh
go test -v ./agent ./coding -run 'Hook|TurnStop|TurnContinue|FinishTurn'
make check
go test -race ./...
```

## What's next

[Phase 10](https://github.com/argobell/tovi/issues/1) adds skills and
prompt templates to the coding environment.
