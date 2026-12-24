# 08 — AgentSession

## What we built

In [Phase 7](07-session-tree.md), the caller saved messages and restored
the selected branch. `coding.AgentSession` now does both. It creates an
`agent.Agent` with the selected tools, restores the branch once and
subscribes to completed messages before the first prompt.

```text
Print CLI or Go application
            │
       AgentSession
        ├── Agent       runs the model and tools
        └── Session     keeps the conversation tree
```

Print mode uses an in-memory session and writes only the final reply to
stdout. The Go SDK can also keep a conversation across runs.

## Save and reopen a conversation offline

Save this program outside the repository and run `go run /path/to/example.go`
from the repository root. The fake provider supplies a scripted reply.
The second agent gets its history from the file.

```go
package main

import (
    "context"
    "fmt"
    "os"
    "path/filepath"

    "github.com/argobell/tovi/ai"
    "github.com/argobell/tovi/coding"
    "github.com/argobell/tovi/coding/session"
)

func check(err error) {
    if err != nil {
        panic(err)
    }
}

func main() {
    dir, err := os.MkdirTemp("", "tovi-")
    check(err)
    defer os.RemoveAll(dir)

    history, err := session.Create(dir, dir)
    check(err)
    config := coding.Config{
        Provider: &ai.FakeProvider{Responses: []ai.FakeResponse{
            {Events: []ai.StreamEvent{ai.Start{}, ai.TextDelta{Delta: "Got it."}, ai.Done{}}},
        }},
        Model:   ai.Model{ID: "demo"},
        Session: history,
    }
    s, err := coding.NewAgentSession(config)
    check(err)
    _, err = s.Prompt(context.Background(), ai.Text("Remember orange."))
    check(err)

    path := filepath.Join(dir, history.Header().ID+".jsonl")
    config.Session, err = session.Open(path)
    check(err)
    restored, err := coding.NewAgentSession(config)
    check(err)
    for _, m := range restored.State().Messages {
        fmt.Println(m.Role(), m.Text())
    }
}
```

```text
user Remember orange.
assistant Got it.
```

After an assistant reply, use `Prompt` for the next question. If the saved
branch ends with a user message or a tool result, `Continue` can request
the next reply without repeating that message.

## Defaults

Supply a provider and a model ID. An empty `System` selects Tovi's default
prompt. Omit `Session` for an in-memory conversation.

| `Config.Tools` | Available tools |
| --- | --- |
| `nil` | `read`, `write`, `edit`, `bash` |
| `[]agent.Tool{}` | None, as with `--no-tools` |
| A non-empty slice | Exactly the supplied tools |

Built-in tools use `Config.CWD`, then the session header's working
directory, then the process working directory. The constructor resolves
the directory once. Caller-supplied tools keep their own configuration.
New session files store an absolute working directory. For older files
with a relative directory, set `Config.CWD` to the original project path
when resuming from a different directory.

## Events and failures

Use `Subscribe(func(coding.Event))` to observe agent events. Call the
returned function to unsubscribe. The session attempts to save each
completed message before notifying subscribers. A `MessageEndEvent` can
still reach subscribers if the write failed. Check the error returned by
`Prompt` or `Continue` and use `State` after the call to see the restored
history. Streaming updates stay in memory. Steering and follow-up
messages enter history when delivered.

Give each session tree one writer. Select a branch before constructing
the agent session. While a run is active, use `State` to inspect it,
`Steer` or `FollowUp` to queue input, and `Abort` to cancel. Concurrent
calls to `Prompt` or `Continue` return `agent.ErrBusy`.

If an append fails, the run stops saving messages and requests cancellation.
When the agent stops, it restores the last successfully appended branch,
clears queued input and returns the write error. You can reuse the agent
session after resolving the storage problem. Check any changes made by
tools before retrying. Restoring history cannot undo those changes.

## Build and test

```sh
go test -v ./coding
make check
go test -race ./...
```

## What's next

[Phase 9](https://github.com/argobell/tovi/issues/1) adds hooks around
tool execution and turn completion, shared by frontends through
`AgentSession`.
