# 05 — Built-in coding tools

## What we built

The loop already knows how to call an `agent.Tool` and send the result
back to the model. The new `coding/tools` package gives it access to files
and commands. A caller chooses which tools the model sees.

```go
a := agent.New(agent.Config{
    Provider: provider,
    Model:    model,
    Tools:    tools.Default(cwd),
})
```

`tools.Default` returns `read`, `write`, `edit` and `bash` on every platform.
On Windows you can choose PowerShell explicitly by including
`tools.PowerShell(cwd)` in your list.

## Choosing tools

Registered tools run directly, without an approval prompt. To let the
model browse files without writing or running commands, register only
`[]agent.Tool{tools.Read(cwd)}`.

The working directory resolves relative paths. Absolute paths, parent
directories and symlinks can lead outside it. Commands run with the
host process's permissions.

The model receives each tool's description and parameter schema. For
example, `edit` explains how to match text, and its `newText` parameter
explains how to delete a block. Each tool also keeps a short summary
and any usage guidelines alongside its definition. Phase 11 will use
these when building the system prompt.

## Reading a project

Start with `{"path":"."}`. A directory read returns one level of entries
sorted by name, including hidden files. A trailing slash marks a directory.
The model can discover paths without running a command.

For a text file, `{"path":"main.go","offset":21,"limit":10}` reads up to
ten lines starting at line 21. The same arguments work for directory
entries. A page holds up to 2,000 lines or 50 KiB. If there is more to
read, the result gives the next offset. A single line larger than the
byte limit returns an error.

PNG, JPEG, GIF and WebP files up to 5 MiB become image blocks. The
provider handles models that cannot accept images.

## Writing and editing

`write` creates parent directories and replaces the whole file, even
when the new content is empty. Use `edit` to change selected text.
Both tools accept regular files and follow links to existing files.
They write to a temporary file in the same directory and rename it
after the write and close succeed. This keeps a failed write from
truncating the original. Replacing a file preserves its permission
bits but gives it a new identity. Other hard links keep the old content.

```json
{
  "path": "hello.go",
  "edits": [
    {"oldText": "package example", "newText": "package hello"},
    {"oldText": "return 1", "newText": "return 2"}
  ]
}
```

Both matches refer to the original file. Each must be unique and
the ranges must be disjoint. Validation finishes before the file is
written. An empty `newText` deletes a block. The result includes the
number of replacements and the first changed line.

`read` and `edit` treat CRLF and LF alike and skip a leading UTF-8 BOM.
`edit` preserves the BOM and all bytes outside the matched ranges.
Inserted lines use the line ending at the start of each match.

## Running commands

`{"command":"go test ./...","timeout":30}` runs a command with a
30-second timeout. Omit `timeout` to use the caller's context alone.
Windows prefers Git Bash for `bash`. The `powershell` tool looks for
`pwsh.exe` first and falls back to Windows PowerShell.

Each call starts a new process with no interactive input. Subscribers
receive combined stdout and stderr in `ToolExecutionUpdate` events.
The final result keeps the last 2,000 lines or 50 KiB. When output is
truncated, `fullOutputPath` points to a temporary log the caller can
remove when done. If saving fails, `fullOutputError` explains why.
The model still receives the tail, and a logging error leaves the
command's exit status unchanged.

An invalid argument, failed edit, nonzero exit or tool timeout gives the
model a tool result with `IsError` set. It can still reply or try a
different approach. Canceling the outer context stops the run and
removes any undelivered log. On Unix, cancellation reaches the process
group while the tool collects output, even if the shell has exited.
On Windows, stopping the process tree requires a live shell process.

## Build and test

```sh
go test ./coding/tools -run TestCodingAgent -v
make check
go test -race ./...
go test -cover ./...
```

`TestCodingAgent` scripts model replies with `ai.FakeProvider`. The tools
run against a real temporary Go module. They list the directory, read a
broken file, fix it and run `go test ./...` without an API key.

## What's next

[Phase 6](https://github.com/argobell/tovi/issues/1) connects the tools
to the print-mode CLI so a user can send one prompt and print the final
reply in the terminal.
