# 14a — TUI foundation

## What we built

Run Tovi in a terminal to keep a conversation open. Each prompt uses the same
[AgentSession](08-agent-session.md), so the agent can refer to earlier replies
and tool results. You can type the next question while it works.

## Try it

Build Tovi with `make build` and [configure a provider](../README.md#quick-start).
Run this command from the repository. On Windows, use `bin\tovi.exe`.

```sh
./bin/tovi --tools read
```

Opening the editor makes no model request. Sending a prompt uses your
configured provider and may incur charges. Ask “Which Go version does go.mod
require?” Then ask “Which file did you read?” Watch for the tool name and
each completed reply.

You can also supply the first prompt on the command line. Tovi sends it once
and keeps the editor open.

```sh
./bin/tovi --tools read "Which Go version does go.mod require?"
```

| Key | Action |
| --- | --- |
| Enter | Send the draft when idle. While busy, keep the draft for later. |
| Shift+Enter or Ctrl+J | Insert a newline. Use Ctrl+J if the terminal sends Enter for both keys. |
| Up / Down | Move through the draft, then browse earlier prompts at its boundaries. |
| Ctrl+U | Delete back to the start of the line. |
| Esc | Interrupt the current task and keep the draft. |
| Ctrl+C | Clear the draft. Press again within 1.3 seconds to exit. |
| Ctrl+D | Exit when idle with an empty editor. |

The editor grows to six visible rows, then scrolls. Paste a Makefile recipe
or a long code sample. A paste with tabs, more than six lines, or more than
600 characters appears as one marker. Delete it in one step or send it to
restore the original text, including indentation. Typing a marker by hand
sends it literally.

On normal exit, Tovi restores the terminal and prints the submitted prompts,
assistant text and tool names once. The shell scrollback can contain pasted
code. Unsent drafts, thinking blocks and tool output stay out of it.

## How it works

The [CLI](../main.go) opens the TUI when both stdin and stdout are terminals
and neither `-p` nor `--mode` selects another mode. Pipes and redirects keep
[print mode](12-print-rendering.md). Explicit `--mode text` runs once even
in a terminal. [RPC](13a-rpc-foundation.md) keeps its own input loop.

The CLI creates one session. The [TUI](../tui/tui.go) subscribes to its
events and runs each prompt in a goroutine. A task gets its own cancellation
context before the goroutine starts, so Esc works immediately. The editor
accepts the next submission once `Prompt` returns. An agent loop can end
while the session still has work to do.

Bubble Tea receives tool names and completed text as messages. The TUI
keeps wrapped rows for display and plain entries for the exit transcript.
Resizing recalculates the available space around the editor and footer.
Spinner ticks reuse the completed rows.

## Build and test

```sh
make check
go test -race -count=1 ./...
go test -count=20 ./tui
```

The tests run offline. To check the terminal by hand, resize it while
editing a multiline draft. Interrupt a request with Esc, send another
prompt, then exit. Check that the shell echoes input and the transcript
contains each reply once.

## What's next

Phase 14b adds streaming replies, scrolling through earlier messages,
basic Markdown, collapsible thinking blocks and token totals.
