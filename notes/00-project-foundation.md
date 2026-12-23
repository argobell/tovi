# 00 — Project Foundation

## What we built

Tovi has one executable. Run it without arguments to see the help text, or use
`tovi --version` to print the development version. These commands work offline
and require no API key.

## Project structure

The repository root contains a single Go module. The entry point lives in
`main.go`, with its tests beside it in `main_test.go`. Build output goes in
`bin/`, which Git ignores.

## CLI entry point

Go starts at `main`. It passes the command-line arguments and standard streams
to `run`, then exits with the returned code. Tests call `run` with buffers so
they can inspect both output streams without launching another process.

| Input | Output | Exit code |
| --- | --- | --- |
| No arguments, `-h` or `--help` | Help on stdout | 0 |
| `-v` or `--version` | `tovi 0.0.1-dev` on stdout | 0 |
| Unknown flag or unexpected argument | Diagnostic on stderr | 2 |

## Why Cobra?

Cobra handles flag parsing, help and version output. Each call to `run` creates
a fresh root command so flag values stay isolated between invocations.
Future agent code can consume ordinary Go values without importing Cobra.

## Build and test

Use Go 1.27.5 or later. The first build downloads missing dependencies.
Run `make deps` to download them ahead of time.

```sh
make help
make run ARGS=--version
make check
```

`make run` calls `make build` and passes `ARGS` to the executable in `bin/`.
`make check` runs `make lint`, `make test`, and `make build`. The lint step
checks formatting and runs `go vet`. Use `make fmt` to apply formatting.
Run `go test -race ./...` for a separate race check.

### Cross-compilation

`make show-platform` prints the host, the local build target, and the
platforms that `make dist` builds. To build only Linux on arm64, run

```sh
make dist PLATFORMS=linux/arm64
```

The result is `bin/dist/tovi-linux-arm64`. Omit `PLATFORMS` to build all
six targets. `make clean` removes both local and cross-compiled binaries.

## What's next

[Phase 1](https://github.com/argobell/tovi/issues/1) introduces messages,
content blocks, tool calls and events shared across model providers.
