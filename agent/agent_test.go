package agent

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/argobell/tovi/ai"
)

func TestAgentPrompt(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{textReply(), textReply()}}
	a := New(Config{Provider: p, Model: ai.Model{ID: "demo", SupportsImages: true}})
	content := []ai.UserContent{ai.Text("describe"), ai.Image([]byte("abc"), "image/png")}
	first, err := a.Prompt(t.Context(), content...)
	if err != nil || first.Text() != "done" {
		t.Fatalf("first reply: %+v, %v", first, err)
	}
	before := a.State()
	content[0] = ai.Text("changed")
	second, err := a.Prompt(t.Context(), ai.Text("why?"))
	if err != nil || second.Text() != "done" || len(p.Calls) != 2 {
		t.Fatalf("second reply: %+v, %v", second, err)
	}
	history := a.State().Messages
	if len(history) != 4 || len(before.Messages) != 2 || !reflect.DeepEqual(history[:2], before.Messages) ||
		!reflect.DeepEqual(p.Calls[1].Messages, history[:3]) || history[2].Text() != "why?" {
		t.Fatalf("history: %+v, requests: %+v", history, p.Calls)
	}
	user := history[0].(ai.UserMessage)
	if user.Text() != "describe" || user.Content[1] != content[1] || !reflect.DeepEqual(history[1], first) {
		t.Fatalf("first turn: %+v", history[:2])
	}
}

func TestAgentContinue(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{textReply(), textReply()}}
	a := New(Config{Provider: p})
	if _, err := a.Continue(t.Context()); err == nil {
		t.Fatal("continued empty history")
	}
	for _, stop := range []ai.StopReason{ai.StopNormal, ai.StopError, ai.StopAborted} {
		if err := a.ReplaceMessages([]ai.Message{&ai.AssistantMessage{StopReason: stop}}); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Continue(t.Context()); err == nil || len(p.Calls) != 0 {
			t.Fatalf("continued from %s", stop)
		}
	}
	user := ai.NewUserMessage(ai.Text("read"))
	for i, history := range [][]ai.Message{
		{user},
		{user, ai.NewAssistantMessage(readCall("a")), ai.NewToolResultMessage("a", "read", ai.Text("found"))},
	} {
		if err := a.ReplaceMessages(history); err != nil {
			t.Fatal(err)
		}
		history[0] = ai.NewUserMessage(ai.Text("changed"))
		reply, err := a.Continue(t.Context())
		if err != nil || reply.Text() != "done" || p.Calls[i].Messages[0].Text() != "read" ||
			len(p.Calls[i].Messages) != len(history) || len(a.State().Messages) != len(history)+1 {
			t.Fatalf("continued: %+v, %v", a.State(), err)
		}
	}
}

func TestAgentEvents(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{toolReply(readCall("a")), textReply()}}
	a := New(Config{Provider: p, Tools: []Tool{fakeTool{}}})
	var history []ai.Message
	var pending []string
	var order []int
	var unsubscribe func()
	unsubscribe = a.Subscribe(func(event Event) {
		order = append(order, 1)
		unsubscribe()
		unsubscribe()
		a.Subscribe(func(Event) { order = append(order, 3) })
	})
	a.Subscribe(func(event Event) {
		order = append(order, 2)
		state := a.State()
		switch e := event.(type) {
		case MessageStartEvent:
			if e.Message.Role() == ai.Assistant && state.StreamingMessage == nil {
				t.Fatal("missing live reply")
			}
		case MessageEndEvent:
			history = append(history, e.Message)
			if state.StreamingMessage != nil {
				t.Fatal("live reply after message end")
			}
		case ToolExecutionStartEvent:
			pending = []string{e.ToolCallID}
		case ToolExecutionEndEvent:
			pending = nil
		case AgentEndEvent:
			if err := a.Reset(); !errors.Is(err, ErrBusy) {
				t.Fatalf("reset during agent_end: %v", err)
			}
		}
		if !state.IsRunning || !reflect.DeepEqual(state.Messages, history) || !slices.Equal(state.PendingToolCalls, pending) {
			t.Fatalf("state at %s: %+v", event.Type(), state)
		}
	})
	reply, err := a.Prompt(t.Context(), ai.Text("read"))
	if err != nil || reply.Text() != "done" || len(history) != 4 || a.State().IsRunning {
		t.Fatalf("state: %+v, %v", a.State(), err)
	}
	if !slices.Equal(order[:4], []int{1, 2, 2, 3}) || slices.Contains(order[1:], 1) {
		t.Fatalf("listener order: %v", order)
	}
}

func TestAgentAbort(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{textReply(), textReply()}}
	a := New(Config{Provider: p})
	a.Abort()
	var ends int
	a.Subscribe(func(event Event) {
		if event.Type() == MessageUpdate && ends == 0 {
			a.Abort()
		}
		if event.Type() == AgentEnd {
			ends++
		}
	})
	reply, err := a.Prompt(t.Context(), ai.Text("start"))
	state := a.State()
	if !errors.Is(err, context.Canceled) || reply.StopReason != ai.StopAborted || reply.Text() != "done" ||
		state.IsRunning || state.ErrorMessage != err.Error() || !reflect.DeepEqual(state.Messages[1], reply) {
		t.Fatalf("aborted: %+v, %v", state, err)
	}
	if _, err := a.Continue(t.Context()); err == nil || len(p.Calls) != 1 {
		t.Fatal("retried aborted reply")
	}
	if _, err := a.Prompt(t.Context(), ai.Text("next")); err != nil || ends != 2 || a.State().ErrorMessage != "" {
		t.Fatalf("next prompt: %+v, %v", a.State(), err)
	}
	if len(a.State().Messages) != 4 || len(p.Calls[1].Messages) != 2 {
		t.Fatalf("history: %+v, requests: %+v", a.State(), p.Calls)
	}
	if err := a.Reset(); err != nil || !reflect.DeepEqual(a.State(), State{}) {
		t.Fatalf("reset: %+v, %v", a.State(), err)
	}
}

func TestAgentBusy(t *testing.T) {
	started := make(chan struct{})
	tool := readTool(func(ctx context.Context, call ai.ToolCall, update func(ToolResult)) (ToolResult, error) {
		close(started)
		<-ctx.Done()
		return ToolResult{}, ctx.Err()
	})
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{toolReply(readCall("a"))}}
	a := New(Config{Provider: p, Tools: []Tool{tool}})
	done := make(chan error, 1)
	go func() {
		reply, err := a.Prompt(t.Context(), ai.Text("read"))
		if reply.StopReason != ai.StopToolUse {
			t.Errorf("lost assistant reply: %+v", reply)
		}
		done <- err
	}()
	<-started
	defer a.Abort()
	_, promptErr := a.Prompt(t.Context(), ai.Text("busy"))
	_, continueErr := a.Continue(t.Context())
	for _, err := range []error{promptErr, continueErr, a.ReplaceMessages(nil), a.Reset()} {
		if !errors.Is(err, ErrBusy) {
			t.Fatalf("expected busy, got %v", err)
		}
	}
	before := a.State()
	a.Abort()
	err := <-done
	after := a.State()
	if !errors.Is(err, context.Canceled) || !slices.Equal(before.PendingToolCalls, []string{"a"}) ||
		after.IsRunning || len(after.PendingToolCalls) != 0 || len(after.Messages) != 3 || !after.Messages[2].(ai.ToolResultMessage).IsError {
		t.Fatalf("before: %+v, after: %+v, %v", before, after, err)
	}
}

func TestAgentStreamingState(t *testing.T) {
	events := []ai.StreamEvent{ai.Start{}, ai.TextDelta{Delta: "a"}}
	for range 256 {
		events = append(events, ai.TextDelta{Delta: "b"})
	}
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Events: append(events, ai.Done{})}}}
	a := New(Config{Provider: p})
	first := make(chan State)
	sent := false
	a.Subscribe(func(event Event) {
		if event.Type() == MessageUpdate && !sent {
			first <- a.State()
			sent = true
		}
	})
	done := make(chan error, 1)
	go func() {
		_, err := a.Prompt(t.Context(), ai.Text("start"))
		done <- err
	}()
	before := <-first
	for range events {
		if m := a.State().StreamingMessage; m != nil && m.StopReason != ai.StopPending {
			t.Errorf("unexpected live message: %+v", m)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if before.StreamingMessage == nil || before.StreamingMessage.Text() != "a" ||
		before.StreamingMessage.StopReason != ai.StopPending || len(before.Messages) != 1 {
		t.Fatalf("first update changed: %+v", before)
	}
}

func TestAgentPartialOwnership(t *testing.T) {
	a := New(Config{})
	text, thought, call := ai.Text("a"), ai.ThinkingContent{Thinking: "plan"}, readCall("a")
	m := ai.NewAssistantMessage(&text, &thought, &call)
	m.Usage = &ai.Usage{Output: 1}
	a.emit(MessageStartEvent{Message: &m})
	first := a.State().StreamingMessage
	text.Text, thought.Thinking, call.Arguments[0], m.Usage.Output = "ab", "later", '!', 2
	current := a.State().StreamingMessage
	a.emit(MessageUpdateEvent{Message: &m})
	for _, snapshot := range []*ai.AssistantMessage{first, current} {
		if snapshot.Text() != "a" || snapshot.ThinkingText() != "plan" || snapshot.ToolCalls()[0].Arguments[0] != '{' || snapshot.Usage.Output != 1 {
			t.Fatalf("shared provider buffer: %+v", snapshot)
		}
	}
}

func TestAgentFailure(t *testing.T) {
	fault := errors.New("offline")
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Err: fault}, textReply()}}
	a := New(Config{Provider: p})
	a.Subscribe(func(event Event) {
		if event.Type() == TurnEnd && len(p.Calls) == 1 && a.State().ErrorMessage != fault.Error() {
			t.Error("missing error at turn end")
		}
	})
	reply, err := a.Prompt(t.Context(), ai.Text("hello"))
	if !errors.Is(err, fault) || reply.StopReason != ai.StopError || a.State().ErrorMessage != fault.Error() {
		t.Fatalf("failure: %+v, %v", a.State(), err)
	}
	if err := a.ReplaceMessages(a.State().Messages[:1]); err != nil || a.State().ErrorMessage != "" {
		t.Fatalf("restore: %+v, %v", a.State(), err)
	}
	if reply, err := a.Continue(t.Context()); err != nil || reply.Text() != "done" {
		t.Fatalf("retry: %+v, %v", reply, err)
	}
}

func BenchmarkAgent(b *testing.B) {
	b.Run("Update", func(b *testing.B) {
		a := New(Config{})
		event := MessageUpdateEvent{Message: &ai.AssistantMessage{Content: ai.Blocks[ai.AssistantContent]{ai.Text("partial")}}}
		for b.Loop() {
			a.emit(event)
		}
	})
	b.Run("Notify", func(b *testing.B) {
		a := New(Config{})
		for range 4 {
			a.Subscribe(func(Event) {})
		}
		for b.Loop() {
			a.emit(TurnStartEvent{})
		}
	})
	b.Run("State", func(b *testing.B) {
		a := New(Config{})
		if err := a.ReplaceMessages(slices.Repeat([]ai.Message{ai.NewUserMessage(ai.Text("hello")), ai.NewAssistantMessage(ai.Text("hi"))}, 50)); err != nil {
			b.Fatal(err)
		}
		for b.Loop() {
			a.State()
		}
	})
}
