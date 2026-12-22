package ai

import "strings"

// StreamEvent is a provider update. A successful stream starts with Start
// and ends with Done. Tool call fragments share a response-local index.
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
type ThinkingDelta struct {
	Partial *AssistantMessage
	Delta   string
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

// Both providers build the response from the same ordered updates.
type response struct {
	message AssistantMessage
	block   strings.Builder
}

func newResponse(model Model) *response {
	m := NewAssistantMessage()
	m.Model, m.Provider = model.ID, model.Provider
	return &response{message: m}
}

func (r *response) update(event StreamEvent) StreamEvent {
	m := &r.message
	switch e := event.(type) {
	case Start:
		return Start{Partial: m}
	case TextDelta:
		e.Partial = m
		appendDelta(r, e.Delta, func(s string) TextContent { return TextContent{Text: s} })
		return e
	case ThinkingDelta:
		e.Partial = m
		appendDelta(r, e.Delta, func(s string) ThinkingContent { return ThinkingContent{Thinking: s} })
		return e
	case ToolCallStart:
		e.Partial = m
		return e
	case ToolCallDelta:
		e.Partial = m
		return e
	case ToolCallEnd:
		m.Content = append(m.Content, e.Call)
		e.Partial = m
		return e
	case Done:
		m.StopReason, m.Usage = e.Message.StopReason, e.Message.Usage
		return Done{Message: *m}
	}
	return event
}

func appendDelta[T AssistantContent](r *response, delta string, makeBlock func(string) T) {
	blocks := r.message.Content
	if i := len(blocks) - 1; i >= 0 {
		if _, ok := blocks[i].(T); ok {
			r.block.WriteString(delta)
			blocks[i] = makeBlock(r.block.String())
			return
		}
	}
	r.block.Reset()
	r.block.WriteString(delta)
	r.message.Content = append(blocks, makeBlock(r.block.String()))
}
