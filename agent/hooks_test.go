package agent

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/argobell/tovi/ai"
)

func TestToolHooks(t *testing.T) {
	unknown := readCall("unknown")
	unknown.Name = "missing"
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{
		toolReply(unknown, readCall("deny"), readCall("fail"), readCall("ok")), textReply(),
	}}
	var order []string
	var turns []Turn
	hooks := Hooks{
		BeforeToolCall: func(ctx context.Context, call ai.ToolCall) error {
			order = append(order, "before "+call.ID)
			if call.ID == "deny" {
				return errors.New("blocked")
			}
			return nil
		},
		AfterToolCall: func(ctx context.Context, call ai.ToolCall, result ToolResult) (ToolResult, error) {
			order = append(order, "after "+call.ID)
			if !result.IsError || result.Text() != "missing file" {
				t.Fatal(result)
			}
			if call.ID == "fail" {
				return result, errors.New("hook failed")
			}
			return ToolResult{Content: []ai.ToolResultContent{ai.Text("found")}, Details: []byte(`{"cached":true}`)}, nil
		},
		FinishTurn: func(ctx context.Context, turn Turn) (TurnDecision, error) {
			order = append(order, "finish")
			turns = append(turns, turn)
			return TurnDefault, nil
		},
	}
	cfg := LoopConfig{Provider: p, Tools: []Tool{fakeTool{}}, Hooks: hooks, Messages: []ai.Message{ai.NewUserMessage(ai.Text("old"))}}
	prompt := ai.NewUserMessage(ai.Text("read"))
	messages, err := RunLoop(t.Context(), cfg, []ai.Message{prompt}, func(event Event) {
		switch e := event.(type) {
		case ToolExecutionStartEvent:
			order = append(order, "start "+e.ToolCallID)
		case ToolExecutionUpdateEvent:
			order = append(order, e.PartialResult.Text())
		case ToolExecutionEndEvent:
			order = append(order, e.Result.Text())
		case MessageEndEvent:
			order = append(order, string(e.Message.Role()))
		case TurnEndEvent:
			order = append(order, "end")
		}
	})
	want := []string{
		"user", "assistant",
		"start unknown", "Unknown tool: missing", "toolResult",
		"start deny", "before deny", "blocked", "toolResult",
		"start fail", "before fail", "reading fail", "after fail", "hook failed", "toolResult",
		"start ok", "before ok", "reading ok", "after ok", "found", "toolResult",
		"finish", "end", "assistant", "finish", "end",
	}
	if err != nil || !slices.Equal(order, want) || len(p.Calls) != 2 {
		t.Fatalf("order %v, err %v", order, err)
	}
	first, last := turns[0], turns[1]
	if !reflect.DeepEqual(first.Messages, p.Calls[1].Messages) || !reflect.DeepEqual(first.NewMessages, messages[:6]) ||
		!reflect.DeepEqual(last.NewMessages, messages) || last.Message.Text() != "done" || len(last.ToolResults) != 0 {
		t.Fatalf("turns: %+v", turns)
	}
	results := first.ToolResults
	if !results[1].IsError || !results[2].IsError || results[3].IsError || string(results[3].Details) != `{"cached":true}` ||
		!reflect.DeepEqual(results[3], messages[5]) {
		t.Fatal(results)
	}
}

func TestTurnContinue(t *testing.T) {
	for _, source := range []string{"none", "tool", "steer", "follow"} {
		t.Run(source, func(t *testing.T) {
			p := &ai.FakeProvider{Responses: []ai.FakeResponse{textReply(), textReply()}}
			if source == "tool" {
				p.Responses[0] = toolReply(readCall("a"))
			}
			var a *Agent
			finish := func(ctx context.Context, turn Turn) (TurnDecision, error) {
				if len(p.Calls) == 2 {
					return TurnDefault, nil
				}
				switch source {
				case "steer":
					a.Steer(ai.Text(source))
				case "follow":
					a.FollowUp(ai.Text(source))
				}
				return TurnContinue, nil
			}
			a = New(Config{Provider: p, Tools: []Tool{fakeTool{}}, Hooks: Hooks{FinishTurn: finish}})
			if _, err := a.Prompt(t.Context(), ai.Text("start")); err != nil || len(p.Calls) != 2 {
				t.Fatalf("requests %d, err %v", len(p.Calls), err)
			}
			history := p.Calls[1].Messages
			if (source == "steer" || source == "follow") && history[len(history)-1].Text() != source {
				t.Fatal(history)
			}
		})
	}
}

func TestTurnStop(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{toolReply(readCall("a")), textReply()}}
	var a *Agent
	finish := func(ctx context.Context, turn Turn) (TurnDecision, error) {
		if len(turn.ToolResults) > 0 {
			a.Steer(ai.Text("next"))
			a.FollowUp(ai.Text("later"))
		}
		return TurnStop, nil
	}
	a = New(Config{Provider: p, Tools: []Tool{fakeTool{}}, Hooks: Hooks{FinishTurn: finish}})
	if _, err := a.Prompt(t.Context(), ai.Text("start")); err != nil {
		t.Fatal(err)
	}
	if s := a.State(); len(p.Calls) != 1 || s.PendingSteering != 1 || s.PendingFollowUp != 1 {
		t.Fatal(s)
	}
	if _, err := a.Continue(t.Context()); err != nil || len(p.Calls) != 2 || a.State().PendingFollowUp != 1 {
		t.Fatalf("state %+v, err %v", a.State(), err)
	}
}

func TestFinishTurnCancellationOrder(t *testing.T) {
	fault := errors.New("finish failed")
	for _, tt := range []struct {
		cancelAt EventType
		want     error
	}{
		{MessageEnd, context.Canceled},
		{TurnEnd, fault},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{textReply()}}
		finish := func(context.Context, Turn) (TurnDecision, error) {
			return TurnContinue, fault
		}
		_, err := RunLoop(ctx, LoopConfig{Provider: p, Hooks: Hooks{FinishTurn: finish}}, nil, func(e Event) {
			if e.Type() == tt.cancelAt {
				cancel()
			}
		})
		cancel()
		if !errors.Is(err, tt.want) || len(p.Calls) != 1 {
			t.Fatalf("cancel at %s: requests %d, got %v, want %v", tt.cancelAt, len(p.Calls), err, tt.want)
		}
	}
}

func TestFinishTurnOnFailure(t *testing.T) {
	fault := errors.New("fault")
	truncated := ai.NewAssistantMessage(readCall("a"))
	truncated.StopReason = ai.StopLength
	for _, tt := range []struct {
		name  string
		reply ai.FakeResponse
		want  error
	}{
		{"provider", ai.FakeResponse{Err: fault}, fault},
		{"length", ai.FakeResponse{Events: []ai.StreamEvent{ai.Done{Message: truncated}}}, nil},
		{"cancel", toolReply(readCall("a"), readCall("b")), context.Canceled},
		{"tool", toolReply(readCall("a"), readCall("b")), fault},
		{"finish", textReply(), fault},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := &ai.FakeProvider{Responses: []ai.FakeResponse{tt.reply}}
			var order []string
			tool := readTool(func(context.Context, ai.ToolCall, func(ToolResult)) (ToolResult, error) {
				order = append(order, "execute")
				return ToolResult{}, fault
			})
			hooks := Hooks{
				BeforeToolCall: func(ctx context.Context, call ai.ToolCall) error {
					order = append(order, "before")
					if tt.name == "cancel" {
						cancel()
					}
					return nil
				},
				AfterToolCall: func(context.Context, ai.ToolCall, ToolResult) (ToolResult, error) {
					t.Fatal("no completed tool result")
					return ToolResult{}, nil
				},
				FinishTurn: func(ctx context.Context, turn Turn) (TurnDecision, error) {
					order = append(order, "finish")
					if tt.name == "finish" {
						return TurnContinue, fault
					}
					return TurnContinue, nil
				},
			}
			cfg := LoopConfig{Provider: p, Tools: []Tool{tool}, Hooks: hooks}
			_, err := RunLoop(ctx, cfg, nil, func(e Event) {
				if e.Type() == TurnEnd || e.Type() == AgentEnd {
					order = append(order, string(e.Type()))
				}
			})
			want := []string{"finish", "turn_end", "agent_end"}
			switch tt.name {
			case "cancel":
				want = append([]string{"before"}, want...)
			case "tool":
				want = append([]string{"before", "execute"}, want...)
			}
			if !errors.Is(err, tt.want) || len(p.Calls) != 1 || !slices.Equal(order, want) {
				t.Fatalf("order %v, requests %d, err %v", order, len(p.Calls), err)
			}
		})
	}
}
