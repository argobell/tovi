# 12 — Print and event rendering

## What we built

[Print mode](06-print-mode-cli.md) runs one prompt. Choose `text` for the
final answer or `json` to follow the run as it happens. Both modes use the
same [AgentSession](08-agent-session.md), tools and exit codes.

```sh
tovi -p "Explain this project"
tovi --mode text "Explain this project"
tovi --mode json --tools read "Explain this project" > events.jsonl
git diff | tovi --mode json --no-tools "Review these changes"
```

Either explicit mode runs once and exits. You can combine it with `-p`.
Redirecting stdin or stdout still selects text by default. The CLI writes
diagnostics to stderr. Keep stderr separate when parsing stdout.

## Read a stream

JSON mode writes one object per line, terminated by LF. The first line
identifies the in-memory session with its version 1 header. The remaining
lines describe the run. A short exchange can look like this.

```jsonl
{"type":"session","version":1,"id":"0123456789abcdef0123456789abcdef","timestamp":"2026-12-25T00:00:00Z","cwd":"/repo"}
{"type":"agent_start"}
{"type":"turn_start"}
{"type":"message_start","role":"user"}
{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"Say hello"}],"timestamp":1798156800000}}
{"type":"message_start","role":"assistant"}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Hello"}}
{"type":"message_end","message":{"role":"assistant","model":"demo","provider":"openai","content":[{"type":"text","text":"Hello"}],"stopReason":"stop","timestamp":1798156800001}}
{"type":"turn_end","stopReason":"stop"}
{"type":"agent_end"}
```

Use `jq` to watch text fragments from every turn or extract complete
messages from a saved stream.

```sh
jq --unbuffered -j 'select(.type == "message_update" and .assistantMessageEvent.type == "text_delta") | .assistantMessageEvent.delta' events.jsonl
jq -c 'select(.type == "message_end") | .message' events.jsonl
```

For a live view, pipe stdout directly to the first filter and omit the
filename. Consume the stream continuously. A slow reader slows the agent.
A single line can contain a large image. Split on LF and allow for large
records. Logs may include user input, provider reasoning, tool arguments,
command output and file contents. Review them before sharing.

## Event fields

Every record has a `type`. The table lists the additional fields.

| Event | Fields |
| --- | --- |
| `agent_start`, `turn_start`, `agent_end` | None |
| `message_start` | `role`, plus `toolCallId` for a tool result |
| `message_update` | `assistantMessageEvent`, plus `usage` when available |
| `message_end` | `message` |
| `tool_execution_start` | `toolCallId`, `toolName`, `args` |
| `tool_execution_update` | `toolCallId`, `toolName`, `partialResult` |
| `tool_execution_end` | `toolCallId`, `toolName`, `isError` |
| `turn_end` | `stopReason` |

Use the nested update type to interpret a fragment.

- `text_delta` and `thinking_delta` carry `delta`. Thinking updates can
  include a `thinkingSignature`.
- `toolcall_start` carries `index`, `id` and `name`. Group argument fragments
  from `toolcall_delta` by `index`. Each `delta` can be incomplete JSON.
- `toolcall_end` carries `index` and the assembled `toolCall`.

Use `message_end.message` as the final record for each message. Replace
any live preview with that message. This keeps a large tool result out of
the start, tool completion, turn and run summaries. Tool progress can
overlap the final result. Match it by `toolCallId`. Skipped calls can
have result messages without execution events.

The CLI follows [Pi's JSONL flow](https://github.com/earendil-works/pi/blob/3065853127b223e54ad207b45bb29f8bfda23239/packages/coding-agent/docs/json.md)
with Tovi's field names and compact events. The Go SDK still exposes
[full events](01-core-types-and-events.md) through `Subscribe`.
`agent.DecodeEvent` expects the SDK format. To decode a complete CLI
message in Go, pass the nested `message` object to `ai.DecodeMessage`.
A captured event stream cannot be opened as a session tree.

## Exit codes

Check the process exit code even after `agent_end`. A tool failure can
be recoverable, and a completed run can still report a truncated answer.

| Code | Meaning |
| --- | --- |
| 0 | Normal completion |
| 1 | Input, execution or output failure, or a truncated response |
| 2 | Invalid arguments or provider configuration |
| 130 | Interrupted by Ctrl+C |

Configuration errors occur before the header. A truncated text response
still goes to stdout. JSON mode preserves events already written. An
encoding or output failure cancels the run and can leave a partial stream.
If the reader keeps the pipe open but stops reading, a write can block.
Press Ctrl+C once to request cancellation and again to force an exit.

## Build and test

```sh
go test -v . ./internal/jsonl -run 'Print|MarshalEvent|MessageUpdate'
make check
go test -race -count=1 ./...
```

Tests run offline with a fake provider and a local HTTP server. The CLI
examples above use your configured provider and may incur charges.

## What's next

[Phase 13](https://github.com/argobell/tovi/issues/1) adds bidirectional
RPC. RPC will reuse the compact events and omit the print-mode header.
