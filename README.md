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
  · <a href="notes/">Development notes</a>
  · <a href="README.zh-CN.md">简体中文</a>
</p>

## Quick start

Use Go 1.27.5 or later. Set `DEEPSEEK_API_KEY` and run a prompt from the repository root.

```sh
export TOVI_PROVIDER=deepseek
export TOVI_MODEL=deepseek-flash
go run . -p --tools read "Explain this project"
git diff | go run . --no-tools "Review this diff"
```

Tovi prints the final reply. By default, the agent can read and edit files and run Bash commands without approval.

See [Print mode](notes/06-print-mode-cli.md) for OpenAI setup and tool selection. Run `make help` for build and test commands.

## Acknowledgments

Tovi is a Go port of [Tau](https://github.com/huggingface/tau) inspired by [Pi](https://github.com/badlogic/pi-mono).
