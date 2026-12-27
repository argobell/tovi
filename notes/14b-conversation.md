# 14b — Conversation

## What we built

Replies now appear as the provider sends them. You can read earlier messages
and edit your next prompt while Tovi works. The [terminal editor](14a-tui-foundation.md)
stays in place as the conversation grows.

## Try it

Run `make build` and [configure a provider](../README.md#quick-start).
This example sends a live request and may incur charges.

```sh
./bin/tovi --no-tools "Explain Go channels with three examples. Use headings and fenced Go code."
```

Type a draft while the reply streams. Scroll up, resize the terminal and
check that the same passage and draft remain visible.

| Action | Result |
| --- | --- |
| PageUp, PageDown or mouse wheel | Read earlier or later lines without moving the editor cursor. |
| Ctrl+End | Return to the latest output and follow new replies. |
| Click the arrow or thinking header | Expand or collapse thinking for that reply, even while it streams. |
| Ctrl+T | Collapse all thinking blocks if any are open, or expand them all. |
| Esc | Interrupt a request and keep the text received so far. |

In terminals that reserve the mouse for the application, use the terminal's
selection override to copy visible text. Try Shift-drag in Ghostty.

The footer shows cumulative input and output tokens. For example,
`↑1.2k ↓350` means roughly 1,200 input tokens and 350 output tokens.
Input includes cache hits. Each model reply can include earlier conversation
history in its input count. A dash means no usage has been reported yet.

## From events to replies

The [frontend](../tui/tui.go) subscribes before calling `Prompt`. The provider
can keep modifying a partial message, so the callback collects text and
thinking separately and sends immutable previews about 30 times per second.
A completed message replaces its preview and contributes usage once.
This also counts model calls between tool runs and during
[automatic continuation](13b-rpc-agent-control.md#when-a-message-arrives-late).
The task stays active until `Prompt` returns.

The [transcript](../tui/transcript.go) keeps wrapped rows for completed
messages. While a reply grows, Tovi reuses completed lines and remembers whether
the next line is inside a code fence. If the final reply changes earlier
text, Tovi lays out the reply again.
Scrolling up records the message, section, source line and display column
at the top of the screen. When the width changes, Tovi finds that location
again in the newly wrapped rows. If resizing or folding a thinking block
brings the latest line into view, Tovi resumes following new output.

Tovi formats headings, lists, bold text, inline code and fenced code blocks.
The exit transcript keeps the original Markdown. It omits thinking, image
data and terminal control sequences. Redacted thinking and signatures stay
out of both views.

## Build and test

```sh
make check
go test -race -count=1 ./...
go test -count=20 ./tui
go test -run '^$' -bench GrowingReply -benchmem ./tui
```

The tests pause a reply before completion, cancel or finish it, and check
the resulting transcript. They also exercise a 1,000-line response, window
resizing, token totals and visibility of thinking blocks. The benchmark
measures updates to a single Markdown reply with 10,000 lines.

## What's next

Phase 14c adds file and command summaries, live shell output, failure
details and expandable tool results.
