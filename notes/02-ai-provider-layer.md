# 02 — AI provider layer

## What we built

A provider streams one response to a request. The `ai` package now includes
an OpenAI-compatible Chat Completions adapter and a scripted fake. The CLI
still only prints help and version information.

A request carries a model, a system instruction, the conversation so far
and any tool definitions. Model IDs come from the caller. The context window
and maximum token count describe model limits. They do not change the request
budget automatically.

## Try a stream offline

Save this example in a temporary Go file outside the repository. From the
repository root, run `go run /path/to/example.go`. It prints `Hello!`.

```go
package main

import (
    "context"
    "fmt"

    "github.com/argobell/tovi/ai"
)

func main() {
    provider := &ai.FakeProvider{Responses: []ai.FakeResponse{
        {Events: []ai.StreamEvent{
            ai.Start{},
            ai.TextDelta{Delta: "Hello!"},
            ai.Done{},
        }},
    }}
    req := ai.Request{
        Model: ai.Model{ID: "demo"},
        Messages: []ai.Message{
            ai.NewUserMessage(ai.TextContent{Text: "Say hello."}),
        },
    }
    for event, err := range provider.Stream(context.Background(), req) {
        if err != nil {
            panic(err)
        }
        switch e := event.(type) {
        case ai.TextDelta:
            fmt.Print(e.Delta)
        case ai.Done:
            req.Messages = append(req.Messages, e.Message)
            fmt.Println()
        }
    }
}
```

The example prints each new fragment as it arrives and saves the completed
reply once. The next request can use that history directly.

Supply fake events as values. `ai.Done{}` completes the assembled reply
with `StopNormal`. To script a specific final reply, set `Done.Message`.
A nil `Content` keeps the assembled blocks. An explicit empty slice clears
them. The fake fills in any missing timestamp, model ID and provider.

Each valid request to a fake stream consumes one scripted response and records
the prepared request in `Calls`. Set `FakeResponse.Err` to simulate a failure after
the scripted updates. Omit `Done` on failure. Use one fake per sequential test.

## Connect a model

Set `OPENAI_API_KEY` in the environment. The optional `OPENAI_BASE_URL`
defaults to `https://api.openai.com/v1`. The adapter appends `/chat/completions`.
Only `OpenAIConfigFromEnv` reads the environment.

Replace the fake setup in the example with the following lines and change
`demo` to a model ID served by your endpoint. Running this version sends a
real request and may incur charges.

```go
config, err := ai.OpenAIConfigFromEnv()
if err != nil {
    panic(err)
}
provider := ai.NewOpenAI(config, nil)
```

Passing nil selects the default HTTP client. Use a context deadline or inject
an HTTP client with a timeout. Breaking before `Done` closes the response
and marks the live message as `aborted` without another event.
Cancellation returns the context error. HTTP failures report the status code
without echoing the response body.

## Preparing conversation history

Both providers prepare a separate slice for each request. They skip assistant
messages marked `error` or `aborted` and reject a `pending` reply. The original
conversation still contains the partial output for display.

If an earlier assistant message requested tools, each call needs a result.
The providers keep the supplied results and fill any gaps with error results
before the next user or assistant message, or at the end of the history.
Each batch is independent, so a later call can reuse an earlier ID.

## How the adapter translates messages

The adapter sends a system message followed by the conversation. It preserves
the order of text and images in user messages. Enable `Model.SupportsImages`
for a vision model. Other models receive an image omission notice.

Assistant tool arguments become JSON strings. Each tool reply refers to its
call ID. Images from related tool replies follow the group in a user message
so parallel tool replies stay together. Thinking blocks stay out of visible
chat history.

## Reading a response

The adapter reads server-sent events synchronously. It handles one choice per
request and stops reading when the consumer exits.

| Event | Meaning |
| --- | --- |
| `Start` | The endpoint accepted the request. |
| `TextDelta` | Append visible text. |
| `ThinkingDelta` | Read the reasoning fragment and its source field in `ThinkingSignature`. |
| `ToolCallStart` | Begin a call at the given index. |
| `ToolCallDelta` | Append a fragment of its JSON arguments. |
| `ToolCallEnd` | The complete call has valid JSON object arguments. |
| `Done` | Save `Message`, including its stop reason and optional usage. |

From `Start` through the last update, `Partial` points to the same live
assistant message. Read it during the iteration to redraw the reply so far.
Treat it as read-only. If another goroutine needs an earlier version, copy
the data it needs before advancing the stream. Only `Done.Message` confirms
that the response finished successfully.

Consecutive text fragments form one block. Switching between text and
thinking starts a new block. Tool argument fragments stay out of the
message until `ToolCallEnd` supplies the validated call.

Fragments for different calls may interleave. `Index` identifies a call
within the response, independently of its position in `Partial.Content`.
The adapter buffers arguments until the call ID and name arrive. Once
`ToolCallStart` announces them, both must stay the same. Only a
`tool_calls` finish produces completed calls, after the whole batch validates.
A `length` finish preserves the limit signal even with incomplete arguments.

The adapter waits for `[DONE]` after the finish reason because usage can arrive
in a separate frame. Cached tokens are included in the input count.
If the stream fails after `Start`, the live message keeps its content and
records the error in `ErrorMessage`. Cancellation and deadlines set
`StopAborted`. Other failures set `StopError`. The iterator returns the
error without emitting `Done`. A stream that ends early returns
`io.ErrUnexpectedEOF`.

## Replaying thinking content

Some endpoints need the model's earlier reasoning when you send back a tool
result. Set `Model.ID` on each request. Append
`Done.Message` to the history before the tool result. Calling `Text()` alone
would lose the reasoning and tool calls.

If `Model.Provider` is empty, the OpenAI adapter uses the endpoint host
including any explicit port. When services share a gateway, give each
service a distinct, stable `Model.Provider` so their histories stay separate.

For Chat Completions, `ThinkingSignature` records the field that supplied
the fragment. If a frame carries several aliases, the adapter checks
`reasoning_content`, `reasoning` and `thinking` in order and uses the
first non-empty value.
A change of field starts a new thinking block.

When the provider and model ID match, the adapter joins blocks for each
field in order, preserving whitespace. It skips redacted blocks and blocks
with missing or unrecognized signatures. A different provider or model ID
also skips replay, as does a saved message with no provider.

## Build and test

```sh
go test -v ./ai
make check
go test -race ./...
```

The HTTP tests run against temporary loopback servers. They need no API key.
`TestThinkingToolRoundTrip` saves a reply as JSON, reloads it and checks
the next request for the reasoning field, tool call and matching result.

## What's next

[Phase 3](https://github.com/argobell/tovi/issues/1) introduces the agent
loop. It will forward streaming updates, use `Done.Message` to decide
which tools to execute and send the results back to the model.
