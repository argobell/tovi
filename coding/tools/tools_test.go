package tools

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
)

func run(t *testing.T, tool agent.Tool, args string) agent.ToolResult {
	t.Helper()
	def := tool.Definition()
	call := ai.ToolCall{ID: "1", Name: def.Name, Arguments: jsontext.Value(args)}
	result, err := tool.Execute(t.Context(), call, nil)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

func contents(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestToolDefinitions(t *testing.T) {
	dir := t.TempDir()
	type schema struct {
		Description string            `json:"description"`
		Properties  map[string]schema `json:"properties"`
		Items       *schema           `json:"items"`
	}
	var check func(string, schema)
	check = func(path string, s schema) {
		for name, param := range s.Properties {
			if param.Description == "" {
				t.Errorf("%s.%s has no description", path, name)
			}
			if param.Items != nil {
				check(path+"."+name+"[]", *param.Items)
			}
		}
	}
	for _, tool := range append(Default(dir), PowerShell(dir)) {
		def := tool.Definition()
		if err := def.Validate(); err != nil {
			t.Fatal(err)
		}
		var params schema
		if err := json.Unmarshal(def.Parameters, &params); err != nil {
			t.Fatal(err)
		}
		check(def.Name, params)
	}
}

func fakeProvider(reply string, calls ...ai.ToolCall) *ai.FakeProvider {
	p := &ai.FakeProvider{}
	for _, call := range calls {
		message := ai.NewAssistantMessage(call)
		message.StopReason = ai.StopToolUse
		p.Responses = append(p.Responses, ai.FakeResponse{Events: []ai.StreamEvent{ai.Done{Message: message}}})
	}
	p.Responses = append(p.Responses, ai.FakeResponse{Events: []ai.StreamEvent{ai.TextDelta{Delta: reply}, ai.Done{}}})
	return p
}

func TestInvalidCallReturnsToModel(t *testing.T) {
	dir := t.TempDir()
	call := ai.ToolCall{ID: "1", Name: "read", Arguments: jsontext.Value(`{"path":".","offset":0}`)}
	p := fakeProvider("invalid offset", call)
	a := agent.New(agent.Config{Provider: p, Model: ai.Model{ID: "demo"}, Tools: []agent.Tool{Read(dir)}})
	got, err := a.Prompt(t.Context(), ai.Text("List the directory"))
	if err != nil || len(p.Calls) != 2 {
		t.Fatalf("calls: %d, error: %v", len(p.Calls), err)
	}
	if defs := p.Calls[0].Tools; len(defs) != 1 || defs[0].Name != "read" {
		t.Fatalf("read-only tools: %v", defs)
	}
	if got.Text() != "invalid offset" || !p.Calls[1].Messages[2].(ai.ToolResultMessage).IsError {
		t.Fatalf("tool error was not returned to model: %v", p.Calls[1].Messages)
	}
}

func TestCanceledWrite(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "f", "old")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	tool := Write(dir)
	_, err := tool.Execute(ctx, ai.ToolCall{Name: "write", Arguments: jsontext.Value(`{"path":"f","content":"new"}`)}, nil)
	if err != context.Canceled || contents(t, dir, "f") != "old" {
		t.Fatalf("write after cancellation: %v", err)
	}
}

func TestCodingAgent(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "go.mod", "module hello\n\ngo 1.27\n")
	put(t, dir, "hello.go", "package hello\nvar N = broken\n")
	p := fakeProvider("done",
		ai.ToolCall{ID: "1", Name: "read", Arguments: jsontext.Value(`{"path":"."}`)},
		ai.ToolCall{ID: "2", Name: "read", Arguments: jsontext.Value(`{"path":"hello.go"}`)},
		ai.ToolCall{ID: "3", Name: "edit", Arguments: jsontext.Value(`{"path":"hello.go","edits":[{"oldText":"broken","newText":"42"}]}`)},
		ai.ToolCall{ID: "4", Name: "bash", Arguments: jsontext.Value(`{"command":"go test ./..."}`)},
	)
	a := agent.New(agent.Config{Provider: p, Model: ai.Model{ID: "demo"}, Tools: Default(dir)})
	var events []agent.EventType
	a.Subscribe(func(e agent.Event) {
		switch e := e.(type) {
		case agent.ToolExecutionStartEvent, agent.ToolExecutionUpdateEvent:
			events = append(events, e.Type())
		case agent.ToolExecutionEndEvent:
			events = append(events, e.Type())
			if e.Result.IsError {
				t.Errorf("%s: %s", e.ToolName, e.Result.Text())
			}
		}
	})
	result, err := a.Prompt(t.Context(), ai.Text("Fix the build"))
	if err != nil || result.Text() != "done" || len(p.Calls) != 5 || contents(t, dir, "hello.go") != "package hello\nvar N = 42\n" {
		t.Fatalf("coding agent: %s %v", result.Text(), err)
	}
	var names []string
	for _, def := range p.Calls[0].Tools {
		names = append(names, def.Name)
	}
	if !slices.Equal(names, []string{"read", "write", "edit", "bash"}) {
		t.Fatalf("default tools: %v", names)
	}
	want := []agent.EventType{
		agent.ToolExecutionStart, agent.ToolExecutionEnd,
		agent.ToolExecutionStart, agent.ToolExecutionEnd,
		agent.ToolExecutionStart, agent.ToolExecutionEnd,
		agent.ToolExecutionStart, agent.ToolExecutionUpdate, agent.ToolExecutionEnd,
	}
	if !slices.Equal(slices.Compact(events), want) {
		t.Fatalf("events: %v", events)
	}
}

type cancelInput struct{ cancel context.CancelFunc }

func (a *cancelInput) UnmarshalJSON([]byte) error {
	a.cancel()
	return nil
}

func TestCancelDuringDecode(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	op := tool[cancelInput]{defaults: cancelInput{cancel}, execute: func(context.Context, cancelInput, func(agent.ToolResult)) (agent.ToolResult, error) {
		t.Fatal("ran tool after cancellation")
		return agent.ToolResult{}, nil
	}}
	_, err := op.Execute(ctx, ai.ToolCall{Arguments: jsontext.Value(`{}`)}, nil)
	if err != context.Canceled {
		t.Fatalf("cancel: %v", err)
	}
}
