# 10 — Skills and prompt templates

## What we built

Suppose you often ask which tests cover a change. Put the question in
`prompts/check.md` and leave two blanks for the package and the change.

```text
Which tests in $1 cover $2?
```

Send `/check agent "tool errors"` to [AgentSession](08-agent-session.md).
The model receives one user message.

```text
Which tests in agent cover tool errors?
```

For a review that also needs a checklist, put the instructions and the
checklist together in a skill. Use `/skill:review` to include those
instructions in a message.

## Try both offline

Save this program outside the repository and run `go run /path/to/example.go`
from the repository root. The fake provider records both requests. The
program prints the user message from each one.

```go
package main

import (
    "context"
    "fmt"
    "os"
    "path/filepath"

    "github.com/argobell/tovi/ai"
    "github.com/argobell/tovi/coding"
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

    write := func(name, text string) {
        path := filepath.Join(dir, name)
        check(os.MkdirAll(filepath.Dir(path), 0700))
        check(os.WriteFile(path, []byte(text), 0600))
    }
    write("prompts/check.md", "Which tests in $1 cover $2?")
    write("skills/review/SKILL.md", `---
description: Review a Go package.
---
Read checklist.md before reviewing the change.`)
    write("skills/review/checklist.md", "Check how the caller handles errors.")

    reply := ai.FakeResponse{Events: []ai.StreamEvent{
        ai.Start{}, ai.TextDelta{Delta: "OK"}, ai.Done{},
    }}
    p := &ai.FakeProvider{Responses: []ai.FakeResponse{reply, reply}}
    s, err := coding.NewAgentSession(coding.Config{
        Provider: p, Model: ai.Model{ID: "demo"}, CWD: dir,
        SkillsDir: "skills", PromptsDir: "prompts",
    })
    check(err)
    for _, text := range []string{`/check agent "tool errors"`, "/skill:review Focus on agent."} {
        _, err := s.Prompt(context.Background(), ai.Text(text))
        check(err)
        messages := p.Calls[len(p.Calls)-1].Messages
        fmt.Println(messages[len(messages)-1].Text())
    }
}
```

With `/tmp/tovi-123` as the temporary directory, the output looks like this.

```text
Which tests in agent cover tool errors?
<skill name="review" location="/tmp/tovi-123/skills/review/SKILL.md">
References are relative to /tmp/tovi-123/skills/review.

Read checklist.md before reviewing the change.
</skill>

Focus on agent.
```

The model gets the directory so it can locate `checklist.md`. The checklist
stays on disk until a tool reads it. The fake provider never requests a read.

## Loading files

Both directories are optional. Relative paths start at the session's
working directory. Print mode leaves both unset, so piped text stays
literal.

`NewAgentSession` looks for `SKILL.md` recursively. Once it finds one,
it leaves the rest of that directory to the skill. A Markdown file directly
inside the skills directory can also define a skill. The YAML header's
`name` takes precedence over the directory name.

`s.Diagnostics()` reports problems found when loading resources. For
example, a missing description in `SKILL.md` skips that skill and adds
a warning with the path and reason. Other skills remain available.

An explicit invocation reads the current body, even if the header sets
`disable-model-invocation: true`. If a skill can no longer be read or
parsed, `AgentSession` keeps the original input. The failure leaves
`Diagnostics()` unchanged.

Templates come from Markdown files directly inside the prompts directory.
The filename supplies the name. A template can include a description and
an argument hint in its YAML header.

```markdown
---
description: Find tests for a change
argument-hint: package change
---
Which tests in $1 cover $2?
```

Without a description, the first nonempty line supplies a short preview.
Start a new session to pick up template edits or newly added files.

To inspect a directory without starting an agent, use `resources.Load`
from `github.com/argobell/tovi/coding/resources`. Its `Skills()` and
`Templates()` methods return copies sorted by name. Call
`text, err := r.Expand(input)` to handle expansion errors directly.
A failed skill invocation returns the original text and the error.
Unknown commands pass through with a nil error.

## Template arguments

| Placeholder | Value for `/check agent "tool errors"` |
| --- | --- |
| `$1` | `agent` |
| `$2` | `tool errors` |
| `$3` | Empty text |
| `$@` or `$ARGUMENTS` | `agent tool errors` |
| `${3:-all}` | `all` |
| `${@:2:1}` | `tool errors` |

Single and double quotes group words. Empty quotes keep an argument's
place. An unmatched opening quote stays in the text. A template without
placeholders ignores its arguments.

Expansion happens once. For example, `/check agent '$1'` gives
`Which tests in agent cover $1?`. Unknown commands pass through unchanged.

## Messages and history

`Prompt`, `Steer` and `FollowUp` expand a command at the start of the
first content block if it is unsigned text. Both `ai.TextContent` and
`*ai.TextContent` work. Images and later blocks stay in place. Queued
messages keep the text they had when they entered the queue.

The session saves the expanded user message. If you edit a template and
reopen the conversation, the old question stays in the history. On a
branch ending with that question, `Continue` requests a reply without
expanding the question again.

## Build and test

```sh
go test -v ./coding/resources
go test -v ./coding -run 'Resources|Expansion|ResourceReplay'
make check
go test -race ./...
```

## What's next

[Phase 11](https://github.com/argobell/tovi/issues/1) adds available skills
to the system prompt so the model can choose when to read one.
