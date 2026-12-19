package agent

import (
	"context"
	"encoding/json/jsontext"

	"github.com/argobell/tovi/ai"
)

type ToolResult struct {
	Content ai.Blocks[ai.ToolResultContent] `json:"content"`
	Details jsontext.Value                  `json:"details,omitzero"`
	IsError bool                            `json:"-"`
}

func (r ToolResult) Text() string { return ai.ToolResultMessage{Content: r.Content}.Text() }
func (r ToolResult) Message(call ai.ToolCall) ai.ToolResultMessage {
	m := ai.NewToolResultMessage(call.ID, call.Name, r.Content...)
	m.Details = r.Details
	m.IsError = r.IsError
	return m
}

// Tool reports progress through an optional callback. Return a failed result
// for errors the model can act on, and a Go error for cancellation or faults.
type Tool interface {
	Definition() ai.Tool
	Execute(ctx context.Context, call ai.ToolCall, onUpdate func(ToolResult)) (ToolResult, error)
}
