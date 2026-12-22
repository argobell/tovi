# 01 — Core types and event model

## What we built

Suppose you ask Tovi to read the build instructions in README.md. A model
might request a file read, wait for the result, then explain how to build
the project. This phase defines the data for that exchange. The examples
below run without a model or file access.

## Messages and content blocks

A conversation is an ordered slice of `ai.Message` values. Each role accepts
its own set of content blocks. The Go interfaces enforce these choices when
you construct a message. The JSON decoder checks them when you load one.

| Message | Allowed blocks |
| --- | --- |
| `UserMessage` | Text, image |
| `AssistantMessage` | Text, thinking, tool call |
| `ToolResultMessage` | Text, image |

```go
request := ai.NewUserMessage(ai.TextContent{Text: "How do I build Tovi?"})
```

Constructors set the timestamp in Unix milliseconds. `Text()` joins visible
text in order. On assistant messages, `ThinkingText()` and `ToolCalls()` let
you read the other blocks separately. Signatures and the `redacted` flag
travel with the relevant blocks.

## Multimodal messages

You can include a screenshot of the build error alongside the question.
Given PNG bytes in `screenshot`, encode them as standard Base64.

```go
request := ai.NewUserMessage(
    ai.TextContent{Text: "Why did this build fail?"},
    ai.ImageContent{
        Data:     base64.StdEncoding.EncodeToString(screenshot),
        MIMEType: "image/png",
    },
)
```

The decoder checks the MIME type and Base64 once. Call `ImageContent.Validate()`
when accepting raw images outside the JSON decoder. A provider will
decide whether a model accepts images.

## Tool calls and results

The model can request a read alongside its reply. The call ID links a result
to its request even when two reads finish in reverse order.

```json
{
  "role": "assistant",
  "timestamp": 1700000000000,
  "stopReason": "toolUse",
  "content": [
    {"type": "text", "text": "I'll check the build instructions."},
    {"type": "toolCall", "id": "a", "name": "read", "arguments": {"path": "README.md"}}
  ]
}
```

An `agent.Tool` describes itself through `Definition()`. Its `Execute` method
accepts a context, a call and an optional progress callback. The tool can
send partial results before returning the final `agent.ToolResult`.

Call `result.Message(call)` to add that result to the conversation.

```json
{
  "role": "toolResult",
  "timestamp": 1700000000001,
  "toolCallId": "a",
  "toolName": "read",
  "content": [{"type": "text", "text": "Run make build."}],
  "details": {"path": "README.md"},
  "isError": false
}
```

A missing file can be returned with `IsError` set so the model can respond.
Use a Go error for cancellation or an execution fault. A streaming assistant
message starts with `stopReason` set to `pending`. A completed response
reports `stop`, `length` or `toolUse`. On failure the message keeps the
content received so far and records `error` or `aborted` with an `errorMessage`.

## Agent events

Events let a subscriber follow the run. For the file read, a terminal could
print each text fragment, display read progress, then render the answer.

| Event | Payload |
| --- | --- |
| `agent_start`, `turn_start` | None |
| `message_start`, `message_end` | Message |
| `message_update` | Live assistant message and the provider update |
| `tool_execution_start` | Call ID, name and arguments |
| `tool_execution_update` | Same fields plus a partial result |
| `tool_execution_end` | Call ID, name, result and error flag |
| `turn_end` | Message and tool results from this turn |
| `agent_end` | Messages from the run |

For incremental output, switch on `MessageUpdateEvent.Event` and append
each `ai.TextDelta.Delta`. To redraw the whole reply, use `Message.Text()`.
The update's `Partial` points to the same read-only message. Copy any data
you want to keep before the next update.

JSON stores the message once and puts the update in `assistantMessageEvent`.
Decoding restores the shared pointer. Older assistant updates without that
field decode with a nil `Event`.

Use `agent.NewToolExecutionEndEvent(call, result)` to construct the final
tool event. The encoder reads `Result.IsError` and writes `isError` once at
the top level of the event.

## JSON serialization

Use `json.Marshal` from `encoding/json/v2` for output. Use `ai.DecodeContent`, `ai.DecodeMessage`,
`ai.DecodeMessages` or `agent.DecodeEvent` for input. These functions select
concrete Go types by `role` or `type`, validate nested values and reject
unknown fields, mismatched field names and duplicate keys. Empty content
encodes as `[]`. Tool arguments and details use `jsontext.Value` from
`encoding/json/jsontext` to preserve large integers. An absent `details` field
stays absent. Explicit empty objects and arrays survive a round trip.

## Package boundaries

The `ai` package owns conversation data and tool descriptions. The `agent`
package imports `ai` and defines executable tools, results and events. Both
packages use only the Go standard library and have no CLI dependencies.

## Build and test

```sh
go test -v ./ai ./agent
make check
go test -race ./...
```

The tests compare JSON with fixed examples and use a fake tool to exercise
progress, failures and cancellation.

## What's next

[Phase 2](https://github.com/argobell/tovi/issues/1) adds model definitions,
provider adapters and streaming updates. Phase 3 will run the agent loop.
