# 07 — Session tree and JSONL persistence

## What we built

Suppose you ask for a name and get two different answers to the same
prompt. A session keeps both answers. Each points to the original prompt,
so you can follow either conversation without copying the shared history.

```text
Choose a name
├── Mikan
└── Tovi
```

`Entries()` returns all three records in append order. `Messages()` follows
the current entry's parents back to the root and reverses that path. With
Tovi selected, the agent sees the question and Tovi.

## Try two branches offline

Save this program outside the repository and run `go run /path/to/example.go`
from the repository root. It uses a temporary directory and needs no API key.

```go
package main

import (
    "fmt"
    "os"
    "path/filepath"

    "github.com/argobell/tovi/ai"
    "github.com/argobell/tovi/coding/session"
)

func check(err error) {
    if err != nil {
        panic(err)
    }
}

func main() {
    dir, err := os.MkdirTemp("", "tovi-session-")
    check(err)
    defer os.RemoveAll(dir)

    s, err := session.Create(".", dir)
    check(err)
    question, err := s.AppendMessage(ai.NewUserMessage(ai.Text("Choose a name")))
    check(err)
    first, err := s.AppendMessage(ai.NewAssistantMessage(ai.Text("Mikan")))
    check(err)
    check(s.Branch(question))
    _, err = s.AppendMessage(ai.NewAssistantMessage(ai.Text("Tovi")))
    check(err)

    path := filepath.Join(dir, s.Header().ID+".jsonl")
    saved, err := session.Open(path)
    check(err)
    fmt.Println(len(saved.Entries()), saved.Messages()[1].Text())
    check(saved.Branch(first))
    fmt.Println(len(saved.Entries()), saved.Messages()[1].Text())
}
```

```text
3 Tovi
3 Mikan
```

Use `session.New(cwd)` to keep the same tree entirely in memory.
`Branch(id)` selects the parent of the next entry. `Branch("")` starts
before the first entry, so the next message becomes another root.

## What survives a restart

`Create(cwd, dir)` resolves both the project directory and the storage
directory to absolute paths. It waits for the first message before
creating `<dir>/<session-id>.jsonl`. `Open(path)` resolves the file path
once, so later changes to the process working directory keep writes in
the original location.

The first line is a version 1 header with the session ID, creation time
and working directory. Each following line is a
typed entry with an ID, a parent ID, a timestamp and a complete message.
A root has `"parentId":null`. Header and entry times use UTC. Messages
keep their original Unix millisecond timestamps.

Opening a file builds the ID index once. The last entry becomes the
current leaf. Selecting Mikan in the example changes only the in-memory
leaf. Reopening still selects Tovi until you append a message under Mikan.

`AppendMessage` rejects nil messages and pending assistant replies. A
reply that ended in an error or cancellation can still be saved.
In-memory sessions store messages directly. File sessions also run the
JSON encoder, which rejects invalid UTF-8, malformed images and tool
results with missing call IDs before writing.

Use one writer per file. Treat message content as read-only. Session files
contain the full conversation, including images, thinking blocks and tool
results. A malformed record, duplicate ID or missing parent stops loading
with the file path and line number.

An interrupted write can leave a partial JSON object at the end of the
file. If the last line ends mid-object without a newline, `Open` restores
the complete entries and leaves the file untouched. The next append
discards the fragment only if its bytes are unchanged. A complete final
entry without a newline is preserved.

## Restore an agent

Pass `saved.Messages()` to `a.ReplaceMessages` on an idle agent. Loading
history never calls a provider or runs tools. After an assistant reply,
use `a.Prompt` for a new question. After a tool result, `a.Continue` can
request the next reply. `TestResumeWithToolResult` exercises this path
with a fake provider.

## Build and test

```sh
go test -v ./coding/session
make check
go test -race ./...
```

## What's next

[Phase 8](https://github.com/argobell/tovi/issues/1) brings the agent
and session together in `AgentSession`. It will subscribe to completed
messages and save them as the agent runs. Print mode still runs a single
prompt without saving a session.
