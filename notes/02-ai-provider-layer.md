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
            ai.Done{Message: ai.AssistantMessage{StopReason: ai.StopNormal}},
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

The fake builds the reply from the request model and scripted updates.
Supply events as values. Only the stop reason and optional usage come
from the scripted `Done.Message`.

Each iteration over a fake stream consumes one scripted response and records
the request in `Calls`. Set `FakeResponse.Err` to simulate a failure after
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
an HTTP client with a timeout. Breaking out of the loop closes the response.
Cancellation returns the context error. HTTP failures report the status code
without echoing the response body.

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
| `ThinkingDelta` | A compatible endpoint supplied reasoning text. |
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

Fragments for different calls may interleave. The adapter groups them by
index and buffers arguments until the call ID and name arrive. Once
`ToolCallStart` announces them, both must stay the same. Only a
`tool_calls` finish produces completed calls, after the whole batch validates.
A `length` finish preserves the limit signal even with incomplete arguments.

The adapter waits for `[DONE]` after the finish reason because usage can arrive
in a separate frame. Cached tokens are included in the input count.
A truncated stream or malformed call returns an error without a successful
`Done` event.

## Build and test

```sh
go test -v ./ai
make check
go test -race ./...
```

The HTTP tests run against temporary loopback servers. They need no API key.

## What's next

[Phase 3](https://github.com/argobell/tovi/issues/1) introduces the agent
loop. It will forward streaming updates, use `Done.Message` to decide
which tools to execute and send the results back to the model.
