package ai

import (
	"cmp"
	"context"
	"errors"
	"iter"
	"slices"
)

// FakeProvider replays one script per request in sequential tests.
type FakeProvider struct {
	Responses []FakeResponse
	Calls     []Request
}

// FakeResponse replays updates by value. A full Done message is authoritative.
// Omit its content to keep the blocks assembled from preceding updates.
type FakeResponse struct {
	Events []StreamEvent
	Err    error
}

func (p *FakeProvider) Stream(ctx context.Context, r Request) iter.Seq2[StreamEvent, error] {
	return streamResponse(ctx, r.Model, func(builder *assistantMessageBuilder, emit func(StreamEvent) bool) error {
		r.Messages, r.Tools = slices.Clone(r.Messages), slices.Clone(r.Tools)
		p.Calls = append(p.Calls, r)
		if len(p.Responses) == 0 {
			return errors.New("fake provider: no response left")
		}
		script := p.Responses[0]
		p.Responses = p.Responses[1:]
		for _, event := range script.Events {
			switch e := event.(type) {
			case Start:
				event = Start{Partial: &builder.message}
			case TextDelta:
				event = builder.appendText(e.Delta)
			case ThinkingDelta:
				event = builder.appendThinking(e.Delta, e.ThinkingSignature)
			case ToolCallStart:
				event = ToolCallStart{Partial: &builder.message, Index: e.Index, ID: e.ID, Name: e.Name}
			case ToolCallDelta:
				event = ToolCallDelta{Partial: &builder.message, Index: e.Index, Delta: e.Delta}
			case ToolCallEnd:
				event = builder.appendToolCall(e.Index, e.Call)
			case Done:
				m := e.Message
				if m.Content == nil {
					m.Content = builder.message.Content
				}
				m.Timestamp = cmp.Or(m.Timestamp, builder.message.Timestamp)
				m.Model = cmp.Or(m.Model, r.Model.ID)
				m.Provider = cmp.Or(m.Provider, r.Model.Provider)
				m.StopReason = cmp.Or(m.StopReason, StopNormal)
				if !m.StopReason.complete() {
					return errors.New("fake provider: Done requires a successful stop reason")
				}
				builder.message = m
				event = Done{Message: m}
			}
			if !emit(event) {
				return nil
			}
		}
		return script.Err
	})
}
