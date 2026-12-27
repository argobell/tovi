package agent

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/argobell/tovi/ai"
)

func TestAgentQueues(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{
		toolReply(readCall("a"), readCall("b")), toolReply(readCall("c")),
		textReply(), textReply(), textReply(),
	}}
	a := New(Config{Provider: p, Tools: []Tool{fakeTool{}}})
	a.FollowUp(ai.Text("summary"))
	a.Steer(ai.Text("first"))
	var history []ai.Message
	var users []string
	var turns int
	a.Subscribe(func(event Event) {
		switch e := event.(type) {
		case TurnStartEvent:
			turns++
		case ToolExecutionStartEvent:
			if e.ToolCallID == "a" {
				content := []ai.UserContent{ai.Text("second"), ai.Image([]byte("abc"), "image/png")}
				a.Steer(content...)
				content[0] = ai.Text("changed")
				a.FollowUp(ai.Text("tests"))
			}
		case MessageStartEvent:
			if e.Message.Role() == ai.User {
				users = append(users, e.Message.Text())
			}
		case MessageEndEvent:
			history = append(history, e.Message)
		case AgentEndEvent:
			if !reflect.DeepEqual(e.Messages, history) {
				t.Errorf("end: %v, history: %v", e.Messages, history)
			}
		}
	})
	reply, err := a.Prompt(t.Context(), ai.Text("start"))
	if err != nil || reply.Text() != "done" || turns != 5 || len(p.Calls) != 5 {
		t.Fatalf("turns: %d, requests: %d, err: %v", turns, len(p.Calls), err)
	}
	state := a.State()
	if state.PendingSteering != 0 || state.PendingFollowUp != 0 || !reflect.DeepEqual(history, state.Messages) ||
		!slices.Equal(users, []string{"start", "first", "second", "summary", "tests"}) {
		t.Fatalf("state: %+v, users: %v", state, users)
	}
	for i, n := range []int{2, 6, 8, 10, 12} {
		if !reflect.DeepEqual(p.Calls[i].Messages, history[:n]) {
			t.Fatalf("request %d: %v", i, p.Calls[i].Messages)
		}
	}
	if history[3].(ai.ToolResultMessage).ToolCallID != "a" || history[4].(ai.ToolResultMessage).ToolCallID != "b" ||
		history[5].(ai.UserMessage).Content[1] != ai.Image([]byte("abc"), "image/png") {
		t.Fatalf("tool batch: %v", history[3:6])
	}
}

func TestAgentContinueQueues(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{textReply(), textReply(), textReply(), textReply(), textReply()}}
	a := New(Config{Provider: p})
	unsubscribe := a.Subscribe(func(e Event) {
		if e.Type() == MessageUpdate {
			a.FollowUp(ai.Text("later"))
			a.Steer(ai.Text("one"))
			a.Steer(ai.Text("two"))
			a.Abort()
		}
	})
	if _, err := a.Prompt(t.Context(), ai.Text("start")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	unsubscribe()
	before := a.State()
	if before.PendingSteering != 2 || before.PendingFollowUp != 1 || len(before.Messages) != 2 {
		t.Fatalf("after abort: %+v", before)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.Continue(ctx); !errors.Is(err, context.Canceled) || a.State().PendingSteering != 2 {
		t.Fatalf("cancelled continuation: %+v, %v", a.State(), err)
	}
	if _, err := a.Continue(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.FollowUp(ai.Text("last"))
	if _, err := a.Continue(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(p.Calls) != 5 || len(p.Calls[1].Messages) != 2 {
		t.Fatalf("requests: %+v", p.Calls)
	}
	for i, want := range []string{"one", "two", "later", "last"} {
		request := p.Calls[i+1].Messages
		if request[len(request)-1].Text() != want {
			t.Fatalf("request %d: %v", i+1, request)
		}
	}
}

func TestHasQueuedMessages(t *testing.T) {
	a := New(Config{})
	for _, enqueue := range []func(...ai.UserContent){a.Steer, a.FollowUp} {
		enqueue(ai.Text("next"))
		if !a.HasQueuedMessages() {
			t.Fatal("missing queued input")
		}
		a.ClearQueues()
		if a.HasQueuedMessages() {
			t.Fatal("queue still populated after clear")
		}
	}
}

func TestAgentClearQueues(t *testing.T) {
	a := New(Config{})
	for _, clear := range []func(){
		a.ClearQueues,
		func() { a.Reset() },
		func() { a.ReplaceMessages([]ai.Message{ai.NewAssistantMessage()}) },
	} {
		a.Steer(ai.Text("one"))
		a.FollowUp(ai.Text("two"))
		clear()
		if s := a.State(); s.PendingSteering != 0 || s.PendingFollowUp != 0 {
			t.Fatalf("queues not cleared: %+v", s)
		}
	}
}

func TestAgentQueueOnFailure(t *testing.T) {
	fault := errors.New("offline")
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Err: fault}, textReply(), textReply()}}
	a := New(Config{Provider: p})
	unsubscribe := a.Subscribe(func(e Event) {
		if e.Type() == TurnEnd {
			a.Steer(ai.Text("retry"))
			a.FollowUp(ai.Text("later"))
		}
	})
	if _, err := a.Prompt(t.Context(), ai.Text("start")); !errors.Is(err, fault) {
		t.Fatal(err)
	}
	unsubscribe()
	if s := a.State(); s.PendingSteering != 1 || s.PendingFollowUp != 1 {
		t.Fatalf("lost queued messages: %+v", s)
	}
	if _, err := a.Prompt(t.Context(), ai.Text("new")); err != nil || len(p.Calls) != 3 ||
		p.Calls[1].Messages[2].Text() != "retry" || p.Calls[2].Messages[4].Text() != "later" {
		t.Fatalf("requests: %+v, %v", p.Calls, err)
	}
}

func TestAgentQueueAtTurnStart(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{textReply()}}
	a := New(Config{Provider: p})
	a.Steer(ai.Text("wait"))
	a.Subscribe(func(e Event) {
		if e.Type() == TurnStart {
			a.Abort()
		}
	})
	_, err := a.Prompt(t.Context(), ai.Text("start"))
	if !errors.Is(err, context.Canceled) || len(p.Calls) != 0 || a.State().PendingSteering != 1 {
		t.Fatalf("cancelled before request: %+v, %v", a.State(), err)
	}
}

func TestAgentQueueOnStartupFailure(t *testing.T) {
	p := &ai.FakeProvider{}
	a := New(Config{Provider: p, Tools: []Tool{fakeTool{}, fakeTool{}}})
	if err := a.ReplaceMessages([]ai.Message{ai.NewAssistantMessage(ai.Text("done"))}); err != nil {
		t.Fatal(err)
	}
	a.Steer(ai.Text("next"))
	if _, err := a.Continue(t.Context()); err == nil || len(p.Calls) != 0 || a.State().PendingSteering != 1 {
		t.Fatalf("failed to start: %+v, %v", a.State(), err)
	}
}

func TestAgentClearDuringContinue(t *testing.T) {
	p := &ai.FakeProvider{}
	a := New(Config{Provider: p})
	if err := a.ReplaceMessages([]ai.Message{ai.NewAssistantMessage(ai.Text("done"))}); err != nil {
		t.Fatal(err)
	}
	a.FollowUp(ai.Text("next"))
	a.Subscribe(func(e Event) {
		if e.Type() == AgentStart {
			a.ClearQueues()
		}
	})
	if _, err := a.Continue(t.Context()); !errors.Is(err, ErrNoQueuedMessage) || len(p.Calls) != 0 || len(a.State().Messages) != 1 {
		t.Fatalf("continued without input: %+v, %v", a.State(), err)
	}
	if _, err := a.Continue(t.Context()); !errors.Is(err, ErrNoQueuedMessage) {
		t.Fatalf("empty queue before start: %v", err)
	}
}

func TestRunLoopEmptyQueues(t *testing.T) {
	empty := func() ai.Message { return nil }
	history := []ai.Message{ai.NewAssistantMessage(ai.Text("previous"))}
	for _, config := range []LoopConfig{
		{},
		{GetSteeringMessage: empty},
		{GetFollowUpMessage: empty},
		{GetSteeringMessage: empty, GetFollowUpMessage: empty},
	} {
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{textReply()}}
		config.Provider, config.Messages = p, history
		messages, err := RunLoop(t.Context(), config, nil, nil)
		if err != nil || len(p.Calls) != 1 || !reflect.DeepEqual(p.Calls[0].Messages, history) ||
			len(messages) != 1 || messages[0].Text() != "done" {
			t.Errorf("requests: %v, messages: %v, err: %v", p.Calls, messages, err)
		}
	}
}

func TestAgentAbortSelectedMessage(t *testing.T) {
	for _, resume := range []bool{false, true} {
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{textReply()}}
		a := New(Config{Provider: p})
		a.Subscribe(func(e Event) {
			if e.Type() == TurnStart && a.State().PendingFollowUp == 0 {
				a.Abort()
			}
		})
		var err error
		if resume {
			if err := a.ReplaceMessages([]ai.Message{ai.NewAssistantMessage(ai.Text("done"))}); err != nil {
				t.Fatal(err)
			}
			a.FollowUp(ai.Text("next"))
			_, err = a.Continue(t.Context())
		} else {
			a.FollowUp(ai.Text("next"))
			_, err = a.Prompt(t.Context(), ai.Text("start"))
		}
		state := a.State()
		n := len(state.Messages)
		if !errors.Is(err, context.Canceled) || state.PendingFollowUp != 0 || n < 2 ||
			state.Messages[n-2].Text() != "next" || state.Messages[n-1].(ai.AssistantMessage).StopReason != ai.StopAborted {
			t.Fatalf("resume %v: state %+v, err %v", resume, state, err)
		}
		if _, err := a.Continue(t.Context()); err == nil {
			t.Fatal("retried consumed message")
		}
	}
}

func TestRunLoopQueueOnLength(t *testing.T) {
	reply := ai.NewAssistantMessage(ai.Text("cut"))
	reply.StopReason = ai.StopLength
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Events: []ai.StreamEvent{ai.Start{}, ai.Done{Message: reply}}}}}
	polls := 0
	next := func() ai.Message {
		polls++
		return nil
	}
	config := LoopConfig{Provider: p, GetSteeringMessage: next, GetFollowUpMessage: next}
	if _, err := RunLoop(t.Context(), config, nil, nil); err != nil || polls != 1 {
		t.Fatalf("queue polls: %d, error: %v", polls, err)
	}
}

func TestAgentConcurrentQueue(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{textReply(), textReply(), textReply()}}
	a := New(Config{Provider: p})
	started, resume := make(chan struct{}), make(chan struct{})
	unsubscribe := a.Subscribe(func(e Event) {
		if e.Type() == MessageUpdate {
			close(started)
			<-resume
		}
	})
	done := make(chan error, 1)
	go func() {
		_, err := a.Prompt(t.Context(), ai.Text("start"))
		done <- err
	}()
	<-started
	unsubscribe()
	a.FollowUp(ai.Text("later"))
	a.Steer(ai.Text("now"))
	before := a.State()
	close(resume)
	if err := <-done; err != nil || before.PendingSteering != 1 || before.PendingFollowUp != 1 ||
		len(p.Calls) != 3 || p.Calls[1].Messages[2].Text() != "now" || p.Calls[2].Messages[4].Text() != "later" {
		t.Fatalf("state: %+v, requests: %+v, err: %v", before, p.Calls, err)
	}
}

func TestQueuedMessages(t *testing.T) {
	a := New(Config{})
	a.FollowUp(ai.Text("later"))
	a.Steer(ai.Text("one"))
	a.Steer(ai.Text("two"), ai.Image([]byte("image"), "image/png"))
	view := a.QueuedMessages()
	view.Steering[0], view.FollowUp[0] = nil, nil
	if _, ok := a.TakeQueuedText(); ok {
		t.Fatal("took a queue containing an image")
	}
	q := a.TakeQueuedMessages()
	if len(q.Steering) != 2 || len(q.FollowUp) != 1 || q.Steering[0].Text() != "one" ||
		q.Steering[1].Text() != "two" || len(q.Steering[1].(ai.UserMessage).Content) != 2 ||
		q.FollowUp[0].Text() != "later" || a.HasQueuedMessages() {
		t.Fatal(q)
	}
	a.Steer(ai.Text("new"))
	if q.Steering[0].Text() != "one" || a.State().PendingSteering != 1 {
		t.Fatal("queue aliases a returned slice")
	}
}

func TestTakeDuringConsumption(t *testing.T) {
	for range 50 {
		a := New(Config{})
		a.Steer(ai.Text("one"))
		a.FollowUp(ai.Text("two"))
		start := make(chan struct{})
		done := make(chan ai.Message, 1)
		go func() {
			<-start
			msg, _ := a.queuedPrompt(t.Context())
			done <- msg
		}()
		close(start)
		view := a.QueuedMessages()
		q := a.TakeQueuedMessages()
		picked := <-done
		if len(view.FollowUp) != 1 || len(q.FollowUp) != 1 || q.FollowUp[0].Text() != "two" || a.HasQueuedMessages() {
			t.Fatal(view, q)
		}
		if picked != nil {
			if picked.Text() != "one" || len(q.Steering) != 0 {
				t.Fatal(picked, q)
			}
		} else if len(q.Steering) != 1 || q.Steering[0].Text() != "one" {
			t.Fatal(q)
		}
	}
}
