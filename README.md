<p align="center">
  <img src="assets/mikan.gif" width="128" height="128" alt="Mikan the fox presses a button on a pocket terminal and jumps when a green check appears">
</p>

<h1 align="center">Tovi</h1>
<p align="center">
  <strong>From intent to code.</strong><br>
  A minimal coding agent for your terminal, written in Go.
</p>

<p align="center">
  <a href="https://github.com/argobell/tovi/issues/1">Roadmap</a>
  · <a href="README.zh-CN.md">简体中文</a>
</p>

## Status

The [core types and events](notes/01-core-types-and-events.md) now cover text and image messages, tool calls, results, and agent events. The [provider layer](notes/02-ai-provider-layer.md) streams OpenAI-compatible Chat Completions and includes an offline example. The CLI currently supports help and version output.

## Build from source

From the repository root, use Go 1.27.5 or later to build and run Tovi.

```sh
go build -o bin/ .
./bin/tovi --help
./bin/tovi --version
```

On Windows, run `bin\tovi.exe`. See the [project foundation notes](notes/00-project-foundation.md) for the CLI design and test commands.

## Acknowledgments

Tovi will reimplement [Tau](https://github.com/huggingface/tau) in Go, following [Pi](https://github.com/badlogic/pi-mono) in keeping the agent core independent of its terminal interface.
