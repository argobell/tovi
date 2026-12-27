<p align="center">
  <img src="assets/mikan.gif" width="128" height="128" alt="Mikan the fox presses a button on a pocket terminal and jumps when a green check appears">
</p>

<h1 align="center">Tovi</h1>
<p align="center">
  <strong>From intent to code.</strong><br>
  A minimal coding agent for your terminal, written in Go.
</p>

<p align="center">
  <a href="#quick-start">Quick start</a>
  · <a href="#go-sdk">Go SDK</a>
  · <a href="https://github.com/argobell/tovi/issues/1">Roadmap</a>
  · <a href="notes/">Development notes</a>
  · <a href="README.zh-CN.md">简体中文</a>
</p>

Tovi can read files, edit code, and run shell commands. Start a conversation in your terminal or pipe in context for a single reply.

```sh
git diff | tovi --no-tools "Write a commit message"
```

## Quick start

Install with Go 1.27.5 or later.

```sh
go install github.com/argobell/tovi@latest
```

Prebuilt binaries for macOS, Linux, and Windows are available on [GitHub Releases](https://github.com/argobell/tovi/releases).

Tovi supports OpenAI and DeepSeek. To try DeepSeek, set `DEEPSEEK_API_KEY` in your shell and run these commands from a project directory.
By default, Tovi can read and write files and run Bash commands without asking for approval.

```sh
export TOVI_PROVIDER=deepseek
export TOVI_MODEL=deepseek-flash

tovi --tools read "Explain how this project works"
```

The first prompt runs immediately. Ask a follow-up in the same session, or run `tovi` without a prompt to start with an empty editor.

## Usage

In the [interactive terminal](notes/14a-tui-foundation.md), press Enter to send, Shift+Enter or Ctrl+J for a new line, and Esc to interrupt. Press Ctrl+D to exit when the editor is empty and the agent is idle.

[Replies stream as they arrive](notes/14b-conversation.md). Scroll with the mouse wheel or PageUp and PageDown. Press Ctrl+End to follow new output again. Click a thinking header to toggle that reply, or press Ctrl+T to toggle all thinking blocks. The footer shows total input and output tokens for the session.

Click a [tool summary](notes/14c-tool-rendering.md) to inspect its result. Ctrl+O toggles all tool details. Shell commands show the last five lines while running and the last ten on failure.

While Tovi works, press Enter to [steer the next turn](notes/14d-agent-control.md) or Alt+Enter to queue a follow-up. Esc keeps waiting messages. Press Enter with an empty editor to continue, or Alt+Up to edit them. Ctrl+/ shows all shortcuts.

Use `-p` for a single reply. Piping input or redirecting output also runs once.

```sh
tovi -p --tools read "Where is authentication handled?"
```

Allow Tovi to read and edit existing files.

```sh
tovi -p --tools read,edit "Fix the typo in README.md"
```

Pipe in test output to diagnose a failure without giving Tovi access to tools.

```sh
go test ./... 2>&1 | tovi --no-tools "Explain the failures"
```

Use `--mode text` for the final reply or `--mode json` to stream [JSONL events](notes/12-print-rendering.md), including tool calls and results.

```sh
tovi --mode json --tools read "Explain this project" > events.jsonl
```

Event logs can contain prompts, model reasoning, file contents and images. Review them before sharing. Run `tovi --help` for all options.

Use [RPC mode](notes/13a-rpc-foundation.md) to keep a conversation open from another program. You can [steer the next turn, queue a follow-up, or resume after cancellation](notes/13b-rpc-agent-control.md).

```sh
tovi --mode rpc --tools read
```

## Go SDK

Add Tovi to an existing Go module.

```sh
go get github.com/argobell/tovi
```

This agent uses DeepSeek's OpenAI-compatible API and only the `read` tool. Set `DEEPSEEK_API_KEY`, save the example as `main.go`, and run `go run main.go` from a directory containing `README.md`.

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding/tools"
)

func main() {
	cfg, err := ai.DeepSeekConfigFromEnv()
	if err != nil {
		log.Fatal(err)
	}

	a := agent.New(agent.Config{
		Provider: ai.NewOpenAI(cfg, nil),
		Model:    ai.Model{Provider: "deepseek", ID: "deepseek-flash"},
		Tools:    []agent.Tool{tools.Read(".")},
	})

	prompt := ai.Text("Read README.md and summarize this project.")
	reply, err := a.Prompt(context.Background(), prompt)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(reply.Text())
}
```

Learn how to [follow events and keep conversation history](notes/04-agent.md) or [choose tools](notes/05-coding-tools.md).

## License

Tovi's code and documentation are available under the [MIT License](LICENSE).
The [Mikan artwork](assets/mikan.gif) is excluded. © 2026 argobell. All rights reserved.
