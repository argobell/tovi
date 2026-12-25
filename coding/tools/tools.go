package tools

import (
	"context"
	"encoding/json/v2"
	"path/filepath"
	"slices"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
)

const (
	maxLines = 2000
	maxBytes = 50 << 10
)

func Default(cwd string) []agent.Tool {
	return []agent.Tool{Read(cwd), Write(cwd), Edit(cwd), Bash(cwd)}
}

type tool[T any] struct {
	definition       ai.Tool
	promptSnippet    string
	promptGuidelines []string
	defaults         T
	execute          func(context.Context, T, func(agent.ToolResult)) (agent.ToolResult, error)
}

func (t tool[T]) Definition() ai.Tool { return t.definition }

func (t tool[T]) PromptInfo() (string, []string) {
	return t.promptSnippet, slices.Clone(t.promptGuidelines)
}

func (t tool[T]) Execute(ctx context.Context, call ai.ToolCall, onUpdate func(agent.ToolResult)) (agent.ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return agent.ToolResult{}, err
	}
	input := t.defaults
	var result agent.ToolResult
	err := json.Unmarshal(call.Arguments, &input, json.RejectUnknownMembers(true))
	if err == nil && ctx.Err() == nil {
		result, err = t.execute(ctx, input, onUpdate)
	}
	if err != nil {
		result = textResult(err.Error())
		result.IsError = true
	}
	return result, ctx.Err()
}

func resolveToCwd(cwd, path string) string {
	if cwd == "" || filepath.IsAbs(path) {
		return path
	}
	return cwd + string(filepath.Separator) + path
}

func textResult(s string) agent.ToolResult {
	return agent.ToolResult{Content: []ai.ToolResultContent{ai.Text(s)}}
}
