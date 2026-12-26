# 13a — RPC foundation

## What we built

An editor can start Tovi as a child process, ask about a file, and then ask
a follow-up question in the same conversation. RPC (remote procedure call)
mode keeps one [AgentSession](08-agent-session.md) alive until the client
closes stdin.

The CLI accepts the same provider, model, and tool options as print mode.
Pass prompts through stdin. A positional prompt or `--print` is an error.

## Try it in a terminal

Build Tovi with `make build` and [configure a provider](../README.md#quick-start).
From this repository, run the following command. On Windows, use
`bin\tovi.exe` for the executable.

```sh
./bin/tovi --mode rpc --tools read
```

Tovi starts silently. Enter one JSON object per line. You can inspect the
initial state without calling the model.

```json
{"id":"1","type":"get_state"}
```

Now send a prompt. This step uses your configured provider and may incur charges.

```json
{"id":"2","type":"prompt","message":"Read go.mod. Which Go version is required?"}
```

The first response confirms acceptance.

```json
{"id":"2","type":"response","command":"prompt","success":true}
```

Watch for `message_update` events with text deltas. Each `message_end` carries
a complete message. After `agent_settled`, inspect the history or ask another
question. Keep stdin open until you finish reading the replies.

```jsonl
{"id":"3","type":"get_messages"}
{"id":"4","type":"prompt","message":"Which file did you read?"}
```

To interrupt the current task without closing the session, send this command.

```json
{"id":"5","type":"abort"}
```

## Protocol

Write UTF-8 JSONL to stdin. Tovi accepts LF and CRLF, skips blank lines,
and writes one JSON object followed by LF to stdout. Read diagnostics from
stderr separately. A line can exceed 64 KiB, especially when a tool returns
an image. Read stdout continuously because a slow reader slows the agent.

Each command has a `type` and an optional string `id`. Use a unique ID for
each outstanding request. A `response` echoes the ID when supplied and
includes `command`, `success`, and either optional `data` or an `error`.
Events belong to the session and have no request ID.

| Command | Input | Result |
| --- | --- | --- |
| `prompt` | Nonblank `message` string | Starts one task. Image input is unsupported. |
| `abort` | None | Requests cancellation. Succeeds when idle. |
| `get_state` | None | Returns `sessionId`, `isRunning`, `messageCount`, `pendingSteering`, `pendingFollowUp`, and `errorMessage` when present. |
| `get_messages` | None | Returns `data.messages`, the completed messages in the active conversation, including tool results. |

A malformed record produces a failed `parse` response. Unknown commands,
invalid parameters, and a second prompt during a run also produce failed
responses. The client can correct the request and continue.

## When is the next prompt safe?

A prompt can start several turns. The following sequence omits the turns
and messages to show the boundaries of a single run.

```jsonl
{"id":"2","type":"response","command":"prompt","success":true}
{"type":"agent_start"}
{"type":"agent_end"}
{"type":"agent_settled","aborted":false}
```

- A successful response means the task started. A rejected prompt produces
  only a failed response.
- `agent_end` finishes one agent loop. The session may still need to recover
  from a failed write or start another loop for [late input](13b-rpc-agent-control.md).
- `agent_settled` arrives once the session can accept another prompt.
  Check `aborted` for cancellation and `error` for a run failure. A tool
  error can be recoverable. Check the final assistant's `stopReason` for
  truncation.

RPC uses [the same compact events as JSON print mode](12-print-rendering.md)
without the session header. Both modes call `coding.MarshalEvent`. Only RPC
adds responses and `agent_settled`. Full SDK events are unchanged.

The session subscription writes events through one synchronized writer. It
does not queue a second copy of the stream. A slow stdout reader therefore
provides natural backpressure, and a failed write cancels the active run.

## A small Python client

Put the built executable on your PATH. This example uses Python's standard
library and makes two model requests. It waits for completion before sending
the next prompt and reads the full text from each completed assistant message.

```python
import json
import subprocess

with subprocess.Popen(
    ["tovi", "--mode", "rpc", "--no-tools"],
    stdin=subprocess.PIPE, stdout=subprocess.PIPE,
    text=True, encoding="utf-8",
) as proc:
    for number, message in enumerate(["Remember orange.", "Which color?"]):
        request = {"id": str(number), "type": "prompt", "message": message}
        print(json.dumps(request), file=proc.stdin, flush=True)
        for line in proc.stdout:
            event = json.loads(line)
            if event["type"] == "response":
                if not event["success"]:
                    raise RuntimeError(event["error"])
            elif event["type"] == "message_end":
                reply = event["message"]
                if reply["role"] == "assistant":
                    print("".join(b["text"] for b in reply["content"] if b["type"] == "text"))
            elif event["type"] == "agent_settled":
                if event["aborted"] or "error" in event:
                    raise RuntimeError(event.get("error", "aborted"))
                break
        else:
            raise RuntimeError("Tovi exited before the task finished")
    proc.stdin.close()
```

## Shutdown and testing

EOF cancels any active task, waits for cleanup, and exits with code 0.
Closing stdin immediately after a prompt can interrupt it. A transport
failure exits with code 1, invalid CLI options or configuration with 2,
and Ctrl+C with 130.

Go hosts can use `rpc.Run(ctx, session, in, out)` with a dedicated session.
On failure or cancellation, Run closes the input if it implements
`io.Closer`. If a custom reader blocks indefinitely, its owner must arrange
to unblock it. A blocked write also needs the client to drain or close its pipe.

The tests use a fake provider and a local HTTP server. They require no API key.

```sh
make check
go test -race -count=1 ./...
go test -count=20 ./rpc
```

## What's next

[Phase 13b](https://github.com/argobell/tovi/issues/1) adds steering,
follow-up messages, queue clearing, and continuation.
