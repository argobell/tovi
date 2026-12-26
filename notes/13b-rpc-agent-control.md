# 13b — RPC agent control

## What we built

Suppose Tovi is reading files to investigate a failing test. You want it
to focus on the Windows build, then summarize the fix. Send `steer` for
the change in direction and `follow_up` for the separate task.

Start [RPC mode](13a-rpc-foundation.md) with a configured provider.

```sh
tovi --mode rpc --tools read
```

Send the first command, then the next two while the agent is working.

```jsonl
{"id":"1","type":"prompt","message":"Investigate the failing test."}
{"id":"2","type":"steer","message":"Focus on the Windows build."}
{"id":"3","type":"follow_up","message":"Summarize the fix in one sentence."}
```

## How the queue works

| Command | Effect |
| --- | --- |
| `steer` | Queue a correction for the next model request. The current tool batch finishes first. |
| `follow_up` | Queue another task. It waits until the model requests no more tools and no steering is waiting. |
| `clear_queue` | Discard both queues. Keep the current task and conversation history. |
| `continue` | Start from the existing conversation without adding a new prompt. |

Both queues accept the same nonblank text as `prompt`. Each preserves
arrival order. The agent takes at most one queued message per turn.
A successful queue response means Tovi accepted the message. Watch for
a user `message_end` to see it enter the history.

Use `get_state` to inspect `pendingSteering` and `pendingFollowUp`.
`get_messages` returns completed messages. A message already selected for
a turn has left the queue, so `clear_queue` cannot recall it.

## When a message arrives late

An agent loop checks the queues before it emits `agent_end`. A subscriber
can still enqueue work during that event. [AgentSession](08-agent-session.md)
checks again before going idle. If the loop finished normally and work
is waiting, the session calls `Agent.Continue` under the same cancellation
context. The original Go call returns the last reply. The session uses
`Agent.HasQueuedMessages()` to check both queues without copying history.

If `clear_queue` removes the last pending message before automatic
continuation picks it up, the task finishes successfully with the previous
reply. An explicit `continue` after an assistant reply still requires
queued input. Go callers can check for `agent.ErrNoQueuedMessage`.

A single accepted RPC request can span two loops. Here are the boundaries
with turns, messages and tool events omitted.

```jsonl
{"id":"1","type":"response","command":"prompt","success":true}
{"type":"agent_start"}
{"type":"agent_end"}
{"type":"agent_start"}
{"type":"agent_end"}
{"type":"agent_settled","aborted":false}
```

The first loop acknowledges the request. Each loop streams its events
directly. Only the outer task emits `agent_settled`. Wait for that event
before starting a new `prompt` or `continue`. A second start while busy
returns an error.

Messages queued after the session goes idle wait for the next start.
By the time a client reads `agent_end`, the session may already be idle.
If timing matters, check the queue counts after `agent_settled`.

## Cancel and resume

Send `abort` and wait for `agent_settled`. Cancellation, a model or hook
error, a length limit, and a hook returning `TurnStop` all stop automatic
continuation. Unconsumed input stays queued. A failed session write
instead restores persisted history and clears the queues.

- Start an empty conversation with `prompt`.
- After an assistant reply, including an aborted reply, `continue` requires
  queued input. To change direction, use `clear_queue` and a fresh `prompt`.
- After a user message or tool result, `continue` can request the next
  assistant reply directly.

## Try it with Python

With the built executable on your PATH, run this standard-library example
using a configured provider. It queues a question while idle, checks the
queue, then continues the same conversation. Both turns may incur charges.

```python
import json
import subprocess

with subprocess.Popen(
    ["tovi", "--mode", "rpc", "--no-tools"],
    stdin=subprocess.PIPE, stdout=subprocess.PIPE,
    text=True, encoding="utf-8",
) as proc:
    def request(kind, **args):
        print(json.dumps({"type": kind, **args}), file=proc.stdin, flush=True)
        reply = json.loads(proc.stdout.readline())
        if not reply["success"]:
            raise RuntimeError(reply["error"])
        return reply.get("data")

    def finish():
        for line in proc.stdout:
            event = json.loads(line)
            if event["type"] == "message_end":
                msg = event["message"]
                if msg["role"] == "assistant":
                    print("".join(b["text"] for b in msg["content"] if b["type"] == "text"))
            if event["type"] == "agent_settled":
                if event["aborted"] or "error" in event:
                    raise RuntimeError(event.get("error", "aborted"))
                return
        raise RuntimeError("Tovi exited before the task finished")

    request("prompt", message="Remember the color orange.")
    finish()
    request("follow_up", message="Which color did I mention?")
    print("Waiting", request("get_state")["pendingFollowUp"])
    request("continue")
    finish()
    proc.stdin.close()
```

This example sends commands one at a time while idle. A client that sends
commands during generation should keep reading stdout and match each
response to its request by `id`. Events can arrive between responses.

## Build and test

```sh
make check
go test -race -count=1 ./...
go test -count=20 ./rpc ./coding
```

The offline tests pause the session inside a tool batch and at
`agent_end` so they can exercise the timing of new messages without sleeps.

## What's next

[Phase 14](https://github.com/argobell/tovi/issues/1) builds an interactive
terminal frontend on the same AgentSession APIs.
