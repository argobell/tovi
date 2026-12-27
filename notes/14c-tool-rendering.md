# 14c — Tool rendering

## What we built

Each tool call gets one row in the [conversation](14b-conversation.md).
Click the row to inspect the result. Ctrl+O expands all tools, or collapses
them if any are open. Ctrl+T still controls thinking independently.

```text
✓ Read   go.mod  ▸
✓ Write  hello.go  128 bytes  ▸
✓ Edit   hello.go  line 4  1 replacement  ▸
✗ Bash   go test ./...  exit 1  0.42s  ▸
  │ FAIL    example.com/hello
```

Read shows a file or directory path. Expand it for text or the MIME type
of an image. Write shows confirmed bytes. Edit shows the first changed
line and the number of replacements. Other tools show a short argument
summary and their returned text.

Bash and PowerShell show the last five lines while running. Success
collapses to a summary. Failure leaves the last ten lines visible, even
when a later step succeeds. Expand a command to see its original line
breaks, retained output and any saved log path. Empty results show
`No output`. When the running tool scrolls out of view, its name and
elapsed time appear above the editor.

Esc interrupts the running task. A cancelled command keeps its recent
output. Later calls in the batch show why they were skipped. On normal
exit, Tovi prints tool summaries and failure tails. Commands and errors
may contain private data, so review the transcript before sharing it.

## Try it

Run `make build` and [configure a provider](../README.md#quick-start).
This example makes a live request with only the read tool enabled.

```sh
./bin/tovi --tools read "Read go.mod and tell me the module name."
```

Click the Read row to compare the answer with the file. Try Ctrl+O,
scroll up and resize the window while editing a draft. In Ghostty,
hold Shift while dragging to select text.

## How results reach the screen

The [TUI](../tui/tools.go) keeps the path or command from the assistant's
tool call and matches it to the result by call ID. This works even when
two calls use the same tool or a skipped call has no execution events.

The [built-in tools](../coding/tools/) expose `WriteDetails`, `EditDetails`
and `ShellDetails` through the existing JSON `details` field. A successful
write now reports `path` and `bytes`, including zero for an empty file.
Older writes without details still show the path and the original result.
Edit and shell results keep their existing field names.

A running command can send fragments of a line. Tovi joins those fragments
before taking the preview and batches redraws with the existing stream
timer. The preview retains at most 50 KiB and displays up to 2,000 lines
when expanded. The final tool result in `message_end` replaces the preview.
Using that message also lets a session with existing history display the
same results without replaying execution or guessing the elapsed time.

## Keeping the editor responsive

Each visible line of a tool result keeps its original line number. For
example, expanding a 50-line failure while reading line 43 keeps that
line in place. Toggling a row reuses the surrounding message layout.
Changing only the terminal height reuses the wrapped conversation.

The editor also reuses its rendered rows and relative cursor position
until the draft, selection, layout or colors change. Deleting a folded
paste removes its range in one edit. Delete on the final character of a
line leaves the line break intact.

## Build and test

```sh
make check
go test -race -count=1 ./...
go test -count=20 ./tui
go test -run '^$' -bench ShellUpdates -benchmem ./tui
```

The tests use a fake provider and temporary files. They exercise file
operations, real shell commands, timeouts, cancellation and saved logs.
The shell test runs PowerShell on Windows and Bash on other platforms.
The benchmark feeds 1,000 output fragments through the stream adapter.

## What's next

Phase 14d adds steering, follow-up messages and queue recovery in the TUI.
