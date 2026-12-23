package agent

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/argobell/tovi/ai"
)

type readTool func(context.Context, ai.ToolCall, func(ToolResult)) (ToolResult, error)

func (readTool) Definition() ai.Tool { return fakeTool{}.Definition() }

func (f readTool) Execute(ctx context.Context, call ai.ToolCall, update func(ToolResult)) (ToolResult, error) {
	return f(ctx, call, update)
}

func readCall(id string) ai.ToolCall {
	return ai.ToolCall{ID: id, Name: "read", Arguments: jsontext.Value(`{"path":"a"}`)}
}

func toolReply(calls ...ai.ToolCall) ai.FakeResponse {
	m := ai.NewAssistantMessage()
	m.StopReason = ai.StopToolUse
	for _, call := range calls {
		m.Content = append(m.Content, call)
	}
	return ai.FakeResponse{Events: []ai.StreamEvent{ai.Start{}, ai.Done{Message: m}}}
}

func textReply() ai.FakeResponse {
	return ai.FakeResponse{Events: []ai.StreamEvent{ai.Start{}, ai.TextDelta{Delta: "done"}, ai.Done{}}}
}

func TestRunLoop(t *testing.T) {
	provider := &ai.FakeProvider{Responses: []ai.FakeResponse{textReply()}}
	history := []ai.Message{ai.NewUserMessage(ai.TextContent{Text: "old"}), nil, nil}
	prompt := ai.NewUserMessage(ai.Text("new"))
	config := LoopConfig{
		Config:   Config{Provider: provider, System: "help", Model: ai.Model{ID: "demo"}},
		Messages: history[:1],
	}
	var events []EventType
	var end AgentEndEvent
	messages, err := RunLoop(t.Context(), config, []ai.Message{prompt}, func(event Event) {
		events = append(events, event.Type())
		switch e := event.(type) {
		case MessageUpdateEvent:
			if e.Message != e.Event.(ai.TextDelta).Partial || e.Message.StopReason != ai.StopPending || e.Message.Text() != "done" {
				t.Fatalf("update: %+v", e)
			}
		case AgentEndEvent:
			end = e
		}
	})
	want := []EventType{AgentStart, TurnStart, MessageStart, MessageEnd, MessageStart, MessageUpdate, MessageEnd, TurnEnd, AgentEnd}
	if err != nil || !slices.Equal(events, want) || len(messages) != 2 || !reflect.DeepEqual(messages, end.Messages) ||
		messages[0].Text() != "new" || messages[1].Text() != "done" {
		t.Fatalf("messages: %v, events: %v, err: %v", messages, events, err)
	}
	req := provider.Calls[0]
	if req.System != config.System || req.Model != config.Model || !reflect.DeepEqual(req.Messages, []ai.Message{history[0], prompt}) ||
		history[1] != nil || history[2] != nil {
		t.Fatalf("request: %+v, history: %v", req, history)
	}
}

func TestRunLoopTools(t *testing.T) {
	unknown := readCall("c")
	unknown.Name = "missing"
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{toolReply(readCall("a"), readCall("b"), unknown), textReply()}}
	var order []string
	tool := readTool(func(ctx context.Context, call ai.ToolCall, update func(ToolResult)) (ToolResult, error) {
		order = append(order, "start "+call.ID)
		result, err := fakeTool{}.Execute(ctx, call, update)
		order = append(order, "end "+call.ID)
		return result, err
	})
	var turns []TurnEndEvent
	messages, err := RunLoop(t.Context(), LoopConfig{Provider: p, Tools: []Tool{tool}}, nil, func(event Event) {
		switch e := event.(type) {
		case ToolExecutionUpdateEvent:
			order = append(order, e.PartialResult.Text())
		case TurnEndEvent:
			turns = append(turns, e)
		}
	})
	want := []string{"start a", "reading a", "end a", "start b", "reading b", "end b"}
	if err != nil || !slices.Equal(order, want) || len(turns) != 2 || len(turns[0].ToolResults) != 3 || len(turns[1].ToolResults) != 0 {
		t.Fatalf("order: %v, turns: %v, err: %v", order, turns, err)
	}
	for i, result := range turns[0].ToolResults {
		if !result.IsError || result.ToolCallID != []string{"a", "b", "c"}[i] || !reflect.DeepEqual(messages[i+1], result) {
			t.Fatalf("result %d: %+v", i, result)
		}
	}
	if len(p.Calls) != 2 || !reflect.DeepEqual(p.Calls[1].Messages, messages[:4]) ||
		!reflect.DeepEqual(p.Calls[1].Tools, []ai.Tool{tool.Definition()}) || messages[4].Text() != "done" {
		t.Fatalf("calls: %+v", p.Calls)
	}
}

func TestRunLoopNoTurnLimit(t *testing.T) {
	p := &ai.FakeProvider{}
	for i := range 9 {
		p.Responses = append(p.Responses, toolReply(readCall(fmt.Sprint(i))))
	}
	p.Responses = append(p.Responses, textReply())
	messages, err := RunLoop(t.Context(), LoopConfig{Provider: p, Tools: []Tool{fakeTool{}}}, nil, nil)
	if err != nil || len(p.Calls) != 10 || len(messages) != 19 || messages[18].Text() != "done" {
		t.Fatalf("turns: %d, messages: %v, err: %v", len(p.Calls), messages, err)
	}
}

func TestRunLoopInterrupted(t *testing.T) {
	fault := errors.New("offline")
	for _, test := range []struct {
		name     string
		response ai.FakeResponse
		want     error
		stop     ai.StopReason
	}{
		{"before start", ai.FakeResponse{Err: fault}, fault, ai.StopError},
		{"partial", ai.FakeResponse{Events: []ai.StreamEvent{ai.Start{}, ai.TextDelta{Delta: "part"}}, Err: fault}, fault, ai.StopError},
		{"cancel", textReply(), context.Canceled, ai.StopAborted},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := &ai.FakeProvider{Responses: []ai.FakeResponse{test.response}}
			var events []EventType
			messages, err := RunLoop(ctx, LoopConfig{Provider: p}, nil, func(e Event) {
				events = append(events, e.Type())
				if e.Type() == MessageUpdate && test.want == context.Canceled {
					cancel()
				}
			})
			if !errors.Is(err, test.want) || len(messages) != 1 || len(p.Calls) != 1 {
				t.Fatalf("got %v %v", messages, err)
			}
			reply := messages[0].(ai.AssistantMessage)
			if reply.StopReason != test.stop || reply.ErrorMessage != test.want.Error() || test.name == "partial" && reply.Text() != "part" {
				t.Fatalf("reply: %+v", reply)
			}
			if !slices.Equal(events[:3], []EventType{AgentStart, TurnStart, MessageStart}) ||
				!slices.Equal(events[len(events)-3:], []EventType{MessageEnd, TurnEnd, AgentEnd}) {
				t.Fatalf("events: %v", events)
			}
		})
	}
}

func TestRunLoopToolFailure(t *testing.T) {
	for _, fault := range []error{errors.New("execution fault"), context.Canceled} {
		ctx, cancel := context.WithCancel(t.Context())
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{toolReply(readCall("a"), readCall("b"), readCall("c"))}}
		tool := readTool(func(ctx context.Context, call ai.ToolCall, update func(ToolResult)) (ToolResult, error) {
			switch call.ID {
			case "a":
				return ToolResult{Content: []ai.ToolResultContent{ai.Text("found")}}, nil
			case "c":
				t.Fatal("ran another tool")
			}
			if fault == context.Canceled {
				cancel()
				return ToolResult{}, ctx.Err()
			}
			return ToolResult{}, fault
		})
		var events []EventType
		var history []ai.Message
		var results []ai.ToolResultMessage
		messages, err := RunLoop(ctx, LoopConfig{Provider: p, Tools: []Tool{tool}}, nil, func(e Event) {
			events = append(events, e.Type())
			switch e := e.(type) {
			case ToolExecutionEndEvent:
				if e.Result.IsError != (e.ToolCallID == "b") {
					t.Fatalf("unexpected execution result: %+v", e)
				}
			case MessageEndEvent:
				history = append(history, e.Message)
			case TurnEndEvent:
				results = e.ToolResults
			}
		})
		cancel()
		want := []EventType{
			AgentStart, TurnStart, MessageStart, MessageEnd,
			ToolExecutionStart, ToolExecutionEnd, MessageStart, MessageEnd,
			ToolExecutionStart, ToolExecutionEnd, MessageStart, MessageEnd,
			MessageStart, MessageEnd, TurnEnd, AgentEnd,
		}
		if !errors.Is(err, fault) || !slices.Equal(events, want) || len(p.Calls) != 1 {
			t.Fatalf("events: %v, err: %v", events, err)
		}
		if len(results) != 3 || !reflect.DeepEqual(messages, history) || results[0].Text() != "found" || results[1].Text() != fault.Error() {
			t.Fatalf("messages: %v, results: %v", messages, results)
		}
		for i, result := range results {
			if result.ToolCallID != []string{"a", "b", "c"}[i] || result.IsError != (i != 0) || !reflect.DeepEqual(result, messages[i+1]) {
				t.Fatalf("result %d: %+v", i, result)
			}
		}
	}
}

func TestRunLoopErrorBeforeCancellation(t *testing.T) {
	fault := errors.New("execution fault")
	tool := readTool(func(context.Context, ai.ToolCall, func(ToolResult)) (ToolResult, error) {
		return ToolResult{}, fault
	})
	for _, at := range []EventType{ToolExecutionEnd, TurnEnd} {
		ctx, cancel := context.WithCancel(t.Context())
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{toolReply(readCall("a"))}}
		messages, err := RunLoop(ctx, LoopConfig{Provider: p, Tools: []Tool{tool}}, nil, func(e Event) {
			if e.Type() == at {
				cancel()
			}
		})
		cancel()
		if !errors.Is(err, fault) || len(messages) != 2 || messages[1].Text() != fault.Error() {
			t.Fatalf("cancel at %s: messages %v, err %v", at, messages, err)
		}
	}
}

func TestRunLoopLength(t *testing.T) {
	m := ai.NewAssistantMessage(ai.TextContent{Text: "cut"}, readCall("a"))
	m.StopReason = ai.StopLength
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Events: []ai.StreamEvent{ai.Start{}, ai.Done{Message: m}}}}}
	var events []EventType
	messages, err := RunLoop(t.Context(), LoopConfig{Provider: p, Tools: []Tool{fakeTool{}}}, nil, func(e Event) {
		events = append(events, e.Type())
	})
	want := []EventType{AgentStart, TurnStart, MessageStart, MessageEnd, MessageStart, MessageEnd, TurnEnd, AgentEnd}
	if err != nil || !slices.Equal(events, want) || len(p.Calls) != 1 || len(messages) != 2 || !reflect.DeepEqual(messages[0], m) {
		t.Fatalf("got %v %v", messages, err)
	}
	if result := messages[1].(ai.ToolResultMessage); !result.IsError || result.ToolCallID != "a" {
		t.Fatalf("result: %+v", result)
	}
}

func TestRunLoopChat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role      string `json:"role"`
				Reasoning string `json:"reasoning_content"`
				Calls     []struct {
					ID string `json:"id"`
				} `json:"tool_calls"`
				ID      string         `json:"tool_call_id"`
				Content jsontext.Value `json:"content"`
			} `json:"messages"`
		}
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			t.Error(err)
			return
		}
		if len(body.Messages) == 1 {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"reasoning_content":"check","tool_calls":[{"index":0,"id":"a","function":{"name":"read","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`)
			return
		}
		if len(body.Messages) != 3 {
			t.Errorf("messages: %v", body.Messages)
			return
		}
		reply, result := body.Messages[1], body.Messages[2]
		if reply.Role != "assistant" || reply.Reasoning != "check" || len(reply.Calls) != 1 || reply.Calls[0].ID != "a" ||
			result.Role != "tool" || result.ID != "a" || string(result.Content) != `"found"` {
			t.Errorf("messages: %+v", body.Messages)
		}
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"found"},"finish_reason":"stop"}]}

data: [DONE]

`)
	}))
	defer server.Close()
	p := ai.NewOpenAI(ai.OpenAIConfig{APIKey: "test", BaseURL: server.URL}, server.Client())
	tool := readTool(func(_ context.Context, _ ai.ToolCall, update func(ToolResult)) (ToolResult, error) {
		result := ToolResult{Content: []ai.ToolResultContent{ai.TextContent{Text: "found"}}}
		update(result)
		return result, nil
	})
	var events []EventType
	var updates []ai.StreamEvent
	messages, err := RunLoop(t.Context(), LoopConfig{Provider: p, Model: ai.Model{ID: "demo"}, Tools: []Tool{tool}},
		[]ai.Message{ai.NewUserMessage(ai.TextContent{Text: "read"})}, func(e Event) {
			events = append(events, e.Type())
			if update, ok := e.(MessageUpdateEvent); ok {
				updates = append(updates, update.Event)
			}
			data, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeEvent(data); err != nil {
				t.Fatalf("event: %s: %v", data, err)
			}
		})
	want := []EventType{
		AgentStart, TurnStart, MessageStart, MessageEnd,
		MessageStart, MessageUpdate, MessageUpdate, MessageUpdate, MessageUpdate, MessageEnd,
		ToolExecutionStart, ToolExecutionUpdate, ToolExecutionEnd, MessageStart, MessageEnd, TurnEnd,
		TurnStart, MessageStart, MessageUpdate, MessageEnd, TurnEnd, AgentEnd,
	}
	if err != nil || !slices.Equal(events, want) || len(messages) != 4 || messages[3].Text() != "found" {
		t.Fatalf("events: %v, messages: %v, err: %v", events, messages, err)
	}
	if updates[0].(ai.ThinkingDelta).Delta != "check" || updates[1].(ai.ToolCallStart).ID != "a" ||
		updates[2].(ai.ToolCallDelta).Delta != "{}" || updates[3].(ai.ToolCallEnd).Call.ID != "a" || updates[4].(ai.TextDelta).Delta != "found" {
		t.Fatalf("updates: %v", updates)
	}
}

func TestRunLoopIncompleteCall(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Events: []ai.StreamEvent{
		ai.Start{}, ai.ToolCallEnd{Call: readCall("a")},
	}}}}
	messages, err := RunLoop(t.Context(), LoopConfig{Provider: p, Tools: []Tool{fakeTool{}}}, nil, func(e Event) {
		if e.Type() == ToolExecutionStart {
			t.Fatal("tool ran before Done")
		}
	})
	if !errors.Is(err, io.ErrUnexpectedEOF) || len(messages) != 1 || messages[0].(ai.AssistantMessage).StopReason != ai.StopError {
		t.Fatalf("got %v, %v", messages, err)
	}
}

func TestRunLoopCancelBeforeExecution(t *testing.T) {
	for _, at := range []EventType{TurnStart, MessageEnd, ToolExecutionStart} {
		ctx, cancel := context.WithCancel(t.Context())
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{toolReply(readCall("a"))}}
		tool := readTool(func(context.Context, ai.ToolCall, func(ToolResult)) (ToolResult, error) {
			t.Fatal("tool ran after cancellation")
			return ToolResult{}, nil
		})
		var last EventType
		messages, err := RunLoop(ctx, LoopConfig{Provider: p, Tools: []Tool{tool}}, nil, func(e Event) {
			last = e.Type()
			if last == at {
				cancel()
			}
		})
		cancel()
		if !errors.Is(err, context.Canceled) || last != AgentEnd || at == TurnStart && len(p.Calls) != 0 {
			t.Fatalf("cancel at %s: %v, last event %s, requests %d", at, err, last, len(p.Calls))
		}
		if at != TurnStart && (len(messages) != 2 || !messages[1].(ai.ToolResultMessage).IsError) {
			t.Fatalf("cancel at %s: %v", at, messages)
		}
	}
}

func TestRunLoopDuplicateTools(t *testing.T) {
	p := &ai.FakeProvider{}
	_, err := RunLoop(t.Context(), LoopConfig{Provider: p, Tools: []Tool{fakeTool{}, fakeTool{}}}, nil, nil)
	if err == nil || len(p.Calls) != 0 {
		t.Fatalf("ambiguous tools: %v, %v", p.Calls, err)
	}
}
