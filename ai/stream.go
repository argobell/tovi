package ai

import (
	"cmp"
	"context"
	"errors"
	"io"
	"iter"
	"strings"
)

// StreamEvent is a provider update. A successful stream starts with Start
// and ends with Done. Index identifies a tool call within this response.
// It is independent of the positions in Partial.Content.
// Partial is a read-only view shared by all updates in a response. It changes
// as the stream advances. Use Done.Message for the completed transcript entry.
type StreamEvent interface{ streamEvent() }

type Start struct {
	Partial *AssistantMessage
}
type TextDelta struct {
	Partial *AssistantMessage
	Delta   string
}

// ThinkingDelta carries a reasoning fragment and provider metadata for replay.
type ThinkingDelta struct {
	Partial           *AssistantMessage
	Delta             string
	ThinkingSignature string
}
type ToolCallStart struct {
	Partial *AssistantMessage
	Index   int
	ID      string
	Name    string
}
type ToolCallDelta struct {
	Partial *AssistantMessage
	Index   int
	Delta   string
}
type ToolCallEnd struct {
	Partial *AssistantMessage
	Index   int
	Call    ToolCall
}
type Done struct {
	Message AssistantMessage
}

func (Start) streamEvent()         {}
func (TextDelta) streamEvent()     {}
func (ThinkingDelta) streamEvent() {}
func (ToolCallStart) streamEvent() {}
func (ToolCallDelta) streamEvent() {}
func (ToolCallEnd) streamEvent()   {}
func (Done) streamEvent()          {}

// assistantMessageBuilder accumulates one reply as the provider streams updates.
type assistantMessageBuilder struct {
	message AssistantMessage
	block   strings.Builder
}

func newAssistantMessageBuilder(model Model) *assistantMessageBuilder {
	m := NewAssistantMessage()
	m.Model, m.Provider, m.StopReason = model.ID, model.Provider, StopPending
	return &assistantMessageBuilder{message: m}
}

func (b *assistantMessageBuilder) lastBlock() AssistantContent {
	if n := len(b.message.Content); n > 0 {
		return b.message.Content[n-1]
	}
	return nil
}

func (b *assistantMessageBuilder) appendText(delta string) TextDelta {
	m := &b.message
	if _, ok := b.lastBlock().(TextContent); !ok {
		b.block.Reset()
		m.Content = append(m.Content, TextContent{})
	}
	b.block.WriteString(delta)
	m.Content[len(m.Content)-1] = TextContent{Text: b.block.String()}
	return TextDelta{Partial: m, Delta: delta}
}

func (b *assistantMessageBuilder) appendThinking(delta, signature string) ThinkingDelta {
	m := &b.message
	if prev, ok := b.lastBlock().(ThinkingContent); !ok || prev.ThinkingSignature != signature {
		b.block.Reset()
		m.Content = append(m.Content, ThinkingContent{})
	}
	b.block.WriteString(delta)
	m.Content[len(m.Content)-1] = ThinkingContent{Thinking: b.block.String(), ThinkingSignature: signature}
	return ThinkingDelta{Partial: m, Delta: delta, ThinkingSignature: signature}
}

func (b *assistantMessageBuilder) appendToolCall(index int, call ToolCall) ToolCallEnd {
	b.message.Content = append(b.message.Content, call)
	return ToolCallEnd{Partial: &b.message, Index: index, Call: call}
}

func (b *assistantMessageBuilder) finish(reason StopReason, usage *Usage) Done {
	b.message.StopReason, b.message.Usage = reason, usage
	return Done{Message: b.message}
}

// Both providers stop immediately if the consumer breaks or cancels between deltas.
func streamResponse(ctx context.Context, model Model, run func(*assistantMessageBuilder, func(StreamEvent) bool) error) iter.Seq2[StreamEvent, error] {
	return func(yield func(StreamEvent, error) bool) {
		if err := ctx.Err(); err != nil {
			yield(nil, err)
			return
		}
		b := newAssistantMessageBuilder(model)
		stopped := false
		err := run(b, func(event StreamEvent) bool {
			if ctx.Err() != nil {
				return false
			}
			_, done := event.(Done)
			stopped = !yield(event, nil) || done
			return !stopped && ctx.Err() == nil
		})
		if stopped {
			if b.message.StopReason == StopPending {
				// A consumer that broke early cannot receive another event.
				b.message.StopReason = StopAborted
				b.message.ErrorMessage = cmp.Or(ctx.Err(), context.Canceled).Error()
			}
			return
		}
		// A producer that returned without Done left a truncated response.
		err = cmp.Or(ctx.Err(), err, io.ErrUnexpectedEOF)
		b.message.StopReason = StopError
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			b.message.StopReason = StopAborted
		}
		b.message.ErrorMessage = err.Error()
		yield(nil, err)
	}
}
