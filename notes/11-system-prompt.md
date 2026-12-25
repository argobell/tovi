# 11 — System prompt assembly

## What we built

A session with only `read` enabled should tell the model how to inspect
files. A session that also enables `edit` should explain how to make a
targeted replacement. `coding.NewAgentSession` now builds the system prompt
once from the tools and resources selected for that session.

Following [Pi's section layout](https://github.com/earendil-works/pi/blob/3065853127b223e54ad207b45bb29f8bfda23239/packages/coding-agent/src/core/system-prompt.ts),
Tovi starts with a plain text introduction and adds sections in order.

| Section | Contents |
| --- | --- |
| `tools` | Enabled tools with summaries, in registration order |
| `rules` | Tool guidelines and two reminders to answer concisely and show file paths clearly |
| `project_context` | Project instructions in the order supplied, each with its source path |
| `skills` | Names, descriptions and file locations for skills the model can use |
| `cwd` | The absolute working directory with forward slashes |

## Inspect a request offline

Save this program outside the repository and run `go run /path/to/example.go`
from the repository root. The fake provider records the same system prompt
that a live provider would receive.

```go
package main

import (
    "context"
    "fmt"

    "github.com/argobell/tovi/agent"
    "github.com/argobell/tovi/ai"
    "github.com/argobell/tovi/coding"
    "github.com/argobell/tovi/coding/tools"
)

func main() {
    p := &ai.FakeProvider{Responses: []ai.FakeResponse{
        {Events: []ai.StreamEvent{ai.Start{}, ai.TextDelta{Delta: "OK"}, ai.Done{}}},
    }}
    s, err := coding.NewAgentSession(coding.Config{
        Provider: p,
        Model:    ai.Model{ID: "demo"},
        System:   "Review Go code.",
        Tools:    []agent.Tool{tools.Read(".")},
        ProjectInstructions: []coding.ProjectInstruction{
            {Path: "AGENTS.md", Content: "Focus on error handling."},
        },
    })
    if err != nil {
        panic(err)
    }
    if _, err := s.Prompt(context.Background(), ai.Text("Review this change.")); err != nil {
        panic(err)
    }
    fmt.Println(p.Calls[0].System)
    fmt.Println("Registered tool", p.Calls[0].Tools[0].Name)
}
```

The prompt starts with `Review Go code.`, followed by the project instructions
and working directory. The final line, `Registered tool read`, shows that the
provider still receives the tool definition. Remove the `System` field to see
the default introduction, tool list and rules. The path in the project
section labels the supplied text. Tovi does not open `AGENTS.md` here.

## SDK behavior

Use named fields in `coding.Config`. The new `ProjectInstructions` field
changes the length of positional literals. A nonempty `coding.Config.System`
replaces the default introduction, tools section and rules. Project
instructions, available skills and the working directory still follow it.
The same applies to `PromptInput.Preamble`. To pass a complete system
prompt unchanged, use the lower-level `agent.Config.System`.

Custom tools still implement `agent.Tool` with `Definition` and `Execute`.
They can add `PromptInfo() (string, []string)` to supply a short summary
and guidelines. Tovi takes the name from `Definition()` and collapses
whitespace in each summary to one line. A tool without a summary stays out
of the list. If all enabled tools lack summaries, Tovi omits the section.
With no tools enabled, the list reads `(none)`.

The session lists skills when it can use `read` or, as a fallback, `bash`.
The model reads a matching skill's file on demand and resolves relative
references from that file's directory before using absolute paths in tool
calls. Skills marked
`disable-model-invocation: true` stay available through explicit
[`/skill:name` commands](10-skills-and-prompt-templates.md).

To render a prompt directly, call `coding.BuildSystemPrompt` with a
`coding.PromptInput`. Supply absolute paths for the working directory
and skill files. The builder performs no file reads. It preserves input
order and produces the same text for the same input.

## Build and test

```sh
go test -v ./coding -run 'SystemPrompt|ToolPrompts|TestConfig'
make check
go test -race -count=1 ./...
```

## What's next

[Phase 12](https://github.com/argobell/tovi/issues/1) adds print and event
rendering. Phase 15 will discover project instructions and resources.
Phase 20 can revisit prompt refresh when it introduces context management.
