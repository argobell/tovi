# 06 — Print-mode CLI

## What we built

Tovi runs one prompt from the terminal. The agent can call tools across
several turns. Only the final assistant text goes to stdout, so a script
can use the answer directly.

## Run a prompt

Build with `make build`. Set the API key for your provider in the shell.
For example, with `DEEPSEEK_API_KEY` set, run

```sh
export TOVI_PROVIDER=deepseek
export TOVI_MODEL=deepseek-flash
./bin/tovi -p --tools read "What does this project do?"
git diff | ./bin/tovi --no-tools "Write a one-line commit message"
```

| Provider | API key | Optional base URL | Default endpoint |
| --- | --- | --- | --- |
| `openai` | `OPENAI_API_KEY` | `OPENAI_BASE_URL` | `https://api.openai.com/v1` |
| `deepseek` | `DEEPSEEK_API_KEY` | `DEEPSEEK_BASE_URL` | `https://api.deepseek.com` |

`--provider` and `--model` override `TOVI_PROVIDER` and `TOVI_MODEL`.
The default provider is OpenAI. Supply a model ID supported by your
endpoint. Both providers use the same adapter, which appends
`/chat/completions` to the base URL.

## Input and tools

Use `-p` or `--print` in a terminal. Redirecting stdin or stdout selects
Print mode automatically. Piped text can be the whole prompt. When you
also supply a positional prompt, Tovi puts the piped text first and
separates the two with a blank line. Quote a multiword prompt.

The default tools are `read`, `write`, `edit`, and `bash`. Tools run with
your permissions and can access paths outside the current directory.
Use `-t read,edit` to enable just those tools or `--no-tools` to disable
all of them. On Windows, `--tools read,write,edit,powershell` selects
PowerShell in place of Bash.

## Output and exit codes

The provider streams internally. The CLI waits for `Agent.Prompt` to
return, then writes the final message's `Text()`. Intermediate replies,
thinking, and tool output stay out of stdout. Diagnostics go to stderr.

| Exit code | Meaning |
| --- | --- |
| 0 | The agent finished normally, or the CLI displayed help or version information. |
| 1 | The run failed or the model reached its output limit. A truncated reply still goes to stdout. |
| 2 | The arguments or provider configuration are invalid. |
| 130 | Ctrl+C interrupted the run. |

A failed tool call goes back to the model so it can retry. Exit code 0
means the agent finished its turn. Verify the result separately when a
script depends on a change, for example by running the project's tests.

## Build and test

```sh
go test -run TestPrint -v .
make check
go test -race ./...
make dist
```

The tests use a fake provider and a local HTTP server. They need no API
key. The examples above contact a real provider and may incur charges.

## What's next

[Phase 7](https://github.com/argobell/tovi/issues/1) adds a session tree
and JSONL storage so a conversation can be reconstructed across runs.
