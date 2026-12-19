package ai

// StreamEvent is a provider update. A successful stream starts with Start
// and ends with Done. Tool call fragments share a response-local index.
type StreamEvent interface{ streamEvent() }

type Start struct{}
type TextDelta struct{ Delta string }
type ThinkingDelta struct{ Delta string }
type ToolCallStart struct {
	Index int
	ID    string
	Name  string
}
type ToolCallDelta struct {
	Index int
	Delta string
}
type ToolCallEnd struct {
	Index int
	Call  ToolCall
}
type Done struct {
	Reason StopReason
	Usage  *Usage
}

func (Start) streamEvent()         {}
func (TextDelta) streamEvent()     {}
func (ThinkingDelta) streamEvent() {}
func (ToolCallStart) streamEvent() {}
func (ToolCallDelta) streamEvent() {}
func (ToolCallEnd) streamEvent()   {}
func (Done) streamEvent()          {}
