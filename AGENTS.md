# Tovi Agent Instructions

Tovi is a Go implementation of Pi's minimalist coding-agent harness architecture. The goal is to develop it incrementally, with each phase clearly documented and tested.

## Project Roadmap

The implementation roadmap is tracked in GitHub issue #1:

- https://github.com/argobell/tovi/issues/1

Use that issue as the primary reference for phase ordering and architectural intent.

## Architecture Principles

Follow Pi's architecture and behavior where applicable. Use idiomatic Go to implement them. Keep abstractions small and introduce them only when needed.

Preserve Pi's core separation of concerns:

```text
Agent         = reusable agent runtime
AgentSession  = coding-agent environment
TUI           = one possible frontend
```

Tovi should be organized around these layers:

```text
ai       provider/model streaming layer
agent    portable agent runtime, loop, tools, and events
coding   CLI app, sessions, resources, skills, extensions, commands, TUI integration
```

Keep the core agent package independent of the CLI, terminal rendering, session file locations, and application-specific resource loading.

## Development Workflow

- Work in small, documented phases.
- Keep changes aligned with the roadmap issue.
- Add or update docs when introducing architectural concepts.
- Add tests for behavior before expanding features.
- Prefer simple, explicit abstractions over framework-heavy designs.
- Keep commits atomic: one coherent feature, fix, docs update, refactor, or cleanup per commit.

## Build and Test

Run `make help` to list the available build and test commands.

## Documentation Expectations

Each substantial phase should leave behind beginner-friendly notes under `notes/` (build journals, design docs, ADRs), explaining:

- what was added
- why it exists
- how to test or use it
