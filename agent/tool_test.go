package agent

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"testing"

	"github.com/argobell/tovi/ai"
)

type fakeTool struct{}

func (fakeTool) Definition() ai.Tool {
	return ai.Tool{Name: "read", Description: "Read a file", Parameters: jsontext.Value(`{"type":"object"}`)}
}

func (fakeTool) Execute(ctx context.Context, call ai.ToolCall, update func(ToolResult)) (ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return ToolResult{}, err
	}
	if update != nil {
		update(ToolResult{Content: []ai.ToolResultContent{ai.TextContent{Text: "reading " + call.ID}}})
	}
	return ToolResult{Content: []ai.ToolResultContent{ai.TextContent{Text: "missing file"}}, Details: call.Arguments, IsError: true}, nil
}

func TestTool(t *testing.T) {
	var tool Tool = fakeTool{}
	call := ai.ToolCall{ID: "a", Name: tool.Definition().Name, Arguments: jsontext.Value(`{"path":"missing"}`)}
	var progress string
	result, err := tool.Execute(t.Context(), call, func(r ToolResult) { progress = r.Message(call).Text() })
	if err != nil || progress != "reading a" {
		t.Fatalf("progress %q, error %v", progress, err)
	}
	m := result.Message(call)
	if !m.IsError || m.ToolCallID != "a" || m.ToolName != "read" || m.Text() != "missing file" || string(m.Details) != string(call.Arguments) || m.Timestamp == 0 {
		t.Fatalf("message = %+v", m)
	}
	if _, err := tool.Execute(t.Context(), call, nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tool.Execute(ctx, call, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}
