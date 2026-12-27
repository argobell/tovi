package coding_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
	"github.com/argobell/tovi/coding/session"
	"github.com/argobell/tovi/coding/tools"
)

func newSession(t *testing.T, cfg coding.Config) *coding.AgentSession {
	t.Helper()
	cfg.Model = ai.Model{ID: "demo"}
	s, err := coding.NewAgentSession(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func fileSession(t *testing.T) (*session.Session, string) {
	t.Helper()
	dir := t.TempDir()
	history, err := session.Create(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	return history, filepath.Join(dir, history.Header().ID+".jsonl")
}

func answer(text string) ai.FakeResponse {
	return ai.FakeResponse{Events: []ai.StreamEvent{ai.Start{}, ai.TextDelta{Delta: text}, ai.Done{}}}
}

func callTool(name, args string) ai.FakeResponse {
	call := ai.ToolCall{ID: "a", Name: name, Arguments: []byte(args)}
	return ai.FakeResponse{Events: []ai.StreamEvent{
		ai.Start{}, ai.ToolCallEnd{Call: call}, ai.Done{Message: ai.AssistantMessage{StopReason: ai.StopToolUse}},
	}}
}

func TestConfig(t *testing.T) {
	for _, cfg := range []coding.Config{
		{Model: ai.Model{ID: "demo"}},
		{Provider: &ai.FakeProvider{}, Model: ai.Model{ID: " "}},
	} {
		if _, err := coding.NewAgentSession(cfg); err == nil {
			t.Errorf("accepted %+v", cfg)
		}
	}

	for _, tt := range []struct {
		tools []agent.Tool
		want  []string
	}{
		{nil, []string{"read", "write", "edit", "bash"}},
		{[]agent.Tool{}, nil},
		{[]agent.Tool{tools.Edit("."), tools.Read(".")}, []string{"edit", "read"}},
	} {
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("ok")}}
		s := newSession(t, coding.Config{Provider: p, Tools: tt.tools, System: "custom"})
		if _, err := s.Prompt(t.Context(), ai.Text("hello")); err != nil {
			t.Fatal(err)
		}
		req := p.Calls[0]
		var names []string
		for _, tool := range req.Tools {
			names = append(names, tool.Name)
		}
		if !slices.Equal(names, tt.want) || !strings.HasPrefix(req.System, "custom\n\n<cwd>") || req.Model.ID != "demo" {
			t.Fatalf("tools %v, system %q, model %q", names, req.System, req.Model.ID)
		}
	}
}

func TestWorkingDirectory(t *testing.T) {
	project, other := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "input"), []byte("orange"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		dir string
		cfg coding.Config
	}{
		{project, coding.Config{}},
		{other, coding.Config{Session: session.New(project)}},
		{other, coding.Config{CWD: project, Session: session.New(other)}},
	} {
		t.Chdir(tt.dir)
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{callTool("read", `{"path":"input"}`), answer("ok")}}
		tt.cfg.Provider = p
		s := newSession(t, tt.cfg)
		t.Chdir(other)
		if _, err := s.Prompt(t.Context(), ai.Text("read")); err != nil {
			t.Fatal(err)
		}
		if got := p.Calls[1].Messages[2].Text(); !strings.Contains(got, "orange") {
			t.Fatal(got)
		}
	}
}

func TestPersistAndResume(t *testing.T) {
	history, path := fileSession(t)
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("A"), answer("B"), answer("C")}}
	s := newSession(t, coding.Config{Provider: p, Session: history})
	var events []agent.EventType
	unsubscribe := s.Subscribe(func(e coding.Event) {
		events = append(events, e.Type())
		if e.Type() == agent.MessageEnd && !reflect.DeepEqual(history.Messages(), s.State().Messages) {
			t.Error("subscriber saw message before persistence")
		}
	})
	var ended int
	s.Subscribe(func(e coding.Event) {
		if e.Type() == agent.MessageEnd {
			ended++
		}
	})
	if _, err := s.Prompt(t.Context(), ai.Text("choose"), ai.Image([]byte("abc"), "image/png")); err != nil {
		t.Fatal(err)
	}
	unsubscribe()
	if _, err := s.Prompt(t.Context(), ai.Text("again")); err != nil {
		t.Fatal(err)
	}
	want := []agent.EventType{
		agent.AgentStart, agent.TurnStart, agent.MessageStart, agent.MessageEnd,
		agent.MessageStart, agent.MessageUpdate, agent.MessageEnd, agent.TurnEnd, agent.AgentEnd,
	}
	if !slices.Equal(events, want) || ended != 4 || len(history.Entries()) != 4 || len(p.Calls[1].Messages) != 3 {
		t.Fatalf("events %v, ended %d, entries %v", events, ended, history.Entries())
	}
	restored, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored.Messages(), s.State().Messages) {
		t.Fatal("history changed on reload")
	}
	first := restored.Entries()[0].ID
	if err := restored.Branch(first); err != nil {
		t.Fatal(err)
	}
	s = newSession(t, coding.Config{Provider: p, Session: restored})
	reply, err := s.Continue(t.Context())
	if err != nil || reply.Text() != "C" || len(p.Calls[2].Messages) != 1 {
		t.Fatalf("continue: %v, %v", reply, err)
	}
	if len(restored.Entries()) != 5 || restored.Entries()[4].ParentID != first || len(s.State().Messages) != 2 {
		t.Fatal(restored.Entries())
	}
}

func TestSessionHooks(t *testing.T) {
	history, path := fileSession(t)
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{callTool("read", `{"path":"missing"}`), answer("done")}}
	hooks := agent.Hooks{
		AfterToolCall: func(context.Context, ai.ToolCall, agent.ToolResult) (agent.ToolResult, error) {
			return agent.ToolResult{Content: []ai.ToolResultContent{ai.Text("cached")}}, nil
		},
		FinishTurn: func(ctx context.Context, turn agent.Turn) (agent.TurnDecision, error) {
			if !reflect.DeepEqual(history.Messages(), turn.Messages) {
				t.Fatal("turn finished before persistence")
			}
			return agent.TurnStop, nil
		},
	}
	s := newSession(t, coding.Config{Provider: p, Session: history, Hooks: hooks})
	if _, err := s.Prompt(t.Context(), ai.Text("read")); err != nil || len(p.Calls) != 1 {
		t.Fatalf("requests %d, err %v", len(p.Calls), err)
	}
	saved, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s = newSession(t, coding.Config{Provider: p, Session: saved})
	if _, err := s.Continue(t.Context()); err != nil {
		t.Fatal(err)
	}
	if result := p.Calls[1].Messages[2].(ai.ToolResultMessage); result.Text() != "cached" || result.IsError {
		t.Fatal(result)
	}
}

func TestResumeWorkingDirectory(t *testing.T) {
	project, other, dir := t.TempDir(), t.TempDir(), t.TempDir()
	t.Chdir(project)
	history, err := session.Create(".", dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := history.AppendMessage(ai.NewUserMessage(ai.Text("write"))); err != nil {
		t.Fatal(err)
	}
	t.Chdir(other)
	saved, err := session.Open(filepath.Join(dir, history.Header().ID+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{
		callTool("write", `{"path":"out","content":"ok"}`), answer("done"),
	}}
	s := newSession(t, coding.Config{Provider: p, Session: saved})
	if _, err := s.Continue(t.Context()); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(project, "out")); err != nil || string(data) != "ok" {
		t.Fatalf("original project: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(other, "out")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected write in current directory: %v", err)
	}
}

func TestToolAndQueues(t *testing.T) {
	history, path := fileSession(t)
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{
		callTool("write", `{"path":"out","content":"ok"}`), answer("done"), answer("summary"),
	}}
	s := newSession(t, coding.Config{Provider: p, Session: history})
	s.Steer(ai.Text("discard"))
	s.ClearQueues()
	s.Subscribe(func(e coding.Event) {
		if e.Type() == agent.ToolExecutionStart {
			s.Steer(ai.Text("check"))
			s.FollowUp(ai.Text("summarize"))
		}
	})
	if _, err := s.Prompt(t.Context(), ai.Text("write")); err != nil {
		t.Fatal(err)
	}
	saved, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	messages := saved.Messages()
	if len(messages) != 7 || !reflect.DeepEqual(messages, s.State().Messages) || len(p.Calls) != 3 {
		t.Fatal(messages)
	}
	result := messages[2].(ai.ToolResultMessage)
	if result.IsError || result.ToolCallID != "a" || messages[3].Text() != "check" || messages[5].Text() != "summarize" {
		t.Fatal(messages)
	}
}

func TestInterruptedReply(t *testing.T) {
	history, path := fileSession(t)
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("partial")}}
	s := newSession(t, coding.Config{Provider: p, Session: history})
	s.Subscribe(func(e coding.Event) {
		if e.Type() == agent.MessageUpdate {
			s.Abort()
		}
	})
	if _, err := s.Prompt(t.Context(), ai.Text("start")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	saved, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	messages := saved.Messages()
	if len(messages) != 2 || messages[1].(ai.AssistantMessage).StopReason != ai.StopAborted ||
		messages[1].Text() != "partial" || !reflect.DeepEqual(messages, s.State().Messages) {
		t.Fatal(messages)
	}
}

func TestAbortAndBusy(t *testing.T) {
	history, path := fileSession(t)
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{callTool("read", `{"path":"input"}`)}}
	s := newSession(t, coding.Config{Provider: p, Session: history})
	started, release := make(chan struct{}), make(chan struct{})
	s.Subscribe(func(e coding.Event) {
		if e.Type() == agent.ToolExecutionStart {
			close(started)
			<-release
		}
	})
	done := make(chan error, 1)
	go func() {
		_, err := s.Prompt(t.Context(), ai.Text("read"))
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("ended before tool execution: %v", err)
	}
	if _, err := s.Continue(t.Context()); !errors.Is(err, agent.ErrBusy) {
		t.Errorf("continue: %v", err)
	}
	if _, err := s.Prompt(t.Context(), ai.Text("busy")); !errors.Is(err, agent.ErrBusy) {
		t.Errorf("prompt: %v", err)
	}
	s.Abort()
	close(release)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	saved, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	messages := saved.Messages()
	if len(messages) != 3 || !messages[2].(ai.ToolResultMessage).IsError || !reflect.DeepEqual(messages, s.State().Messages) {
		t.Fatal(messages)
	}
}

func TestFirstWriteFailure(t *testing.T) {
	history, path := fileSession(t)
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	p := &ai.FakeProvider{}
	s := newSession(t, coding.Config{Provider: p, Session: history})
	if _, err := s.Prompt(t.Context(), ai.Text("start")); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if len(p.Calls) != 0 || len(s.State().Messages) != 0 || len(history.Entries()) != 0 {
		t.Fatalf("calls %d, state %+v, entries %v", len(p.Calls), s.State(), history.Entries())
	}
}

func TestPersistenceFailure(t *testing.T) {
	history, path := fileSession(t)
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{callTool("write", `{"path":"out","content":"lost"}`), answer("recovered")}}
	s := newSession(t, coding.Config{Provider: p, Session: history})
	unsubscribe := s.Subscribe(func(e coding.Event) {
		if e.Type() == agent.ToolExecutionStart {
			t.Fatal("tool started after a failed write")
		}
		if e.Type() == agent.MessageUpdate {
			s.Steer(ai.Text("discard"))
			s.FollowUp(ai.Text("discard"))
			if err := os.Rename(path, path+".moved"); err != nil {
				t.Fatal(err)
			}
		}
	})
	if _, err := s.Prompt(t.Context(), ai.Text("write")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected file error, got %v", err)
	}
	unsubscribe()
	state := s.State()
	if state.IsRunning || state.PendingFollowUp != 0 || state.PendingSteering != 0 || len(state.Messages) != 1 || !reflect.DeepEqual(state.Messages, history.Messages()) {
		t.Fatal(state)
	}
	if err := os.Rename(path+".moved", path); err != nil {
		t.Fatal(err)
	}
	reply, err := s.Continue(t.Context())
	if err != nil || reply.Text() != "recovered" || len(p.Calls) != 2 || len(p.Calls[1].Messages) != 1 {
		t.Fatalf("%v %v", reply, err)
	}
	saved, err := session.Open(path)
	if err != nil || !reflect.DeepEqual(saved.Messages(), s.State().Messages) {
		t.Fatalf("reopen: %v, %v", saved, err)
	}
}

func TestAutomaticContinuation(t *testing.T) {
	history, path := fileSession(t)
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("first"), answer("second"), answer("last"), answer("explicit")}}
	s := newSession(t, coding.Config{Provider: p, Session: history})
	var starts, ends int
	s.Subscribe(func(e coding.Event) {
		switch e.Type() {
		case agent.AgentStart:
			starts++
		case agent.AgentEnd:
			ends++
			if !s.State().IsRunning {
				t.Fatal("idle before settlement")
			}
			if _, err := s.Continue(t.Context()); !errors.Is(err, agent.ErrBusy) {
				t.Fatal(err)
			}
			switch ends {
			case 1:
				s.FollowUp(ai.Text("later"))
			case 2:
				s.Steer(ai.Text("now"))
			}
		}
	})
	reply, err := s.Prompt(t.Context(), ai.Text("start"))
	if err != nil || reply.Text() != "last" || starts != 3 || ends != 3 || s.State().IsRunning {
		t.Fatalf("reply %v, starts %d, ends %d, err %v", reply, starts, ends, err)
	}
	saved, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	messages := saved.Messages()
	if len(messages) != 6 || messages[2].Text() != "later" || messages[4].Text() != "now" || !reflect.DeepEqual(messages, s.State().Messages) {
		t.Fatal(messages)
	}
	s.FollowUp(ai.Text("when ready"))
	if len(p.Calls) != 3 || s.State().PendingFollowUp != 1 {
		t.Fatal(s.State())
	}
	if reply, err = s.Continue(t.Context()); err != nil || reply.Text() != "explicit" || len(p.Calls) != 4 {
		t.Fatal(reply, err)
	}
}

func TestContinuationStops(t *testing.T) {
	fault := errors.New("offline")
	for _, tc := range []struct {
		name string
		want error
	}{
		{"abort", context.Canceled}, {"length", nil}, {"stop", nil}, {"hook error", fault}, {"provider error", fault},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := answer("first")
			if tc.name == "length" {
				first.Events[2] = ai.Done{Message: ai.AssistantMessage{StopReason: ai.StopLength}}
			}
			if tc.name == "provider error" {
				first = ai.FakeResponse{Err: fault}
			}
			p := &ai.FakeProvider{Responses: []ai.FakeResponse{first, answer("resumed")}}
			hooks := agent.Hooks{FinishTurn: func(context.Context, agent.Turn) (agent.TurnDecision, error) {
				if tc.name == "stop" {
					return agent.TurnStop, nil
				}
				if tc.name == "hook error" && len(p.Calls) == 1 {
					return agent.TurnDefault, fault
				}
				return agent.TurnDefault, nil
			}}
			s := newSession(t, coding.Config{Provider: p, Hooks: hooks})
			unsubscribe := s.Subscribe(func(e coding.Event) {
				if e.Type() == agent.AgentEnd {
					s.FollowUp(ai.Text("queued"))
					if tc.name == "abort" {
						s.Abort()
					}
				}
			})
			_, err := s.Prompt(t.Context(), ai.Text("start"))
			unsubscribe()
			if !errors.Is(err, tc.want) || len(p.Calls) != 1 || s.State().PendingFollowUp != 1 {
				t.Fatalf("err %v, state %+v", err, s.State())
			}
			if reply, err := s.Continue(t.Context()); err != nil || reply.Text() != "resumed" {
				t.Fatal(reply, err)
			}
		})
	}
}

func TestConcurrentSessionQueue(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("first"), answer("last")}}
	s := newSession(t, coding.Config{Provider: p})
	ending := make(chan struct{})
	s.Subscribe(func(e coding.Event) {
		if e.Type() == agent.AgentEnd && len(p.Calls) == 1 {
			close(ending)
		}
	})
	queued := make(chan struct{})
	go func() {
		<-ending
		s.Steer(ai.Text("late"))
		close(queued)
	}()
	if _, err := s.Prompt(t.Context(), ai.Text("start")); err != nil {
		t.Fatal(err)
	}
	<-queued
	if s.State().PendingSteering == 1 {
		if _, err := s.Continue(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(p.Calls) != 2 || s.State().PendingSteering != 0 || len(s.State().Messages) != 4 {
		t.Fatal(s.State())
	}
}

func TestAbortAutomaticContinuation(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("first"), answer("second")}}
	s := newSession(t, coding.Config{Provider: p})
	starts := 0
	unsubscribe := s.Subscribe(func(e coding.Event) {
		switch e.Type() {
		case agent.AgentEnd:
			if starts == 1 {
				s.FollowUp(ai.Text("next"))
			}
		case agent.AgentStart:
			starts++
			if starts == 2 {
				s.Abort()
			}
		}
	})
	reply, err := s.Prompt(t.Context(), ai.Text("start"))
	unsubscribe()
	if !errors.Is(err, context.Canceled) || reply.Text() != "first" || s.State().PendingFollowUp != 1 || len(p.Calls) != 1 {
		t.Fatal(reply, err, s.State())
	}
	if reply, err := s.Continue(t.Context()); err != nil || reply.Text() != "second" || len(p.Calls[1].Messages) != 3 {
		t.Fatal(reply, err)
	}
}

func TestClearAutomaticContinuation(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("first")}}
	s := newSession(t, coding.Config{Provider: p})
	starts := 0
	s.Subscribe(func(e coding.Event) {
		switch e.Type() {
		case agent.AgentStart:
			starts++
			if starts == 2 {
				s.ClearQueues()
			}
		case agent.AgentEnd:
			if starts == 1 {
				s.FollowUp(ai.Text("discard"))
			}
		}
	})
	reply, err := s.Prompt(t.Context(), ai.Text("start"))
	if err != nil || reply.Text() != "first" || starts != 2 || len(p.Calls) != 1 {
		t.Fatalf("reply %v, starts %d, calls %d, err %v", reply, starts, len(p.Calls), err)
	}
	if state := s.State(); state.ErrorMessage != "" || state.PendingFollowUp != 0 || len(state.Messages) != 2 {
		t.Fatal(state)
	}
	if _, err := s.Continue(t.Context()); err == nil {
		t.Fatal("explicit continuation requires queued input")
	}
}

func TestTakeAutomaticContinuation(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("last reply")}}
	s := newSession(t, coding.Config{Provider: p})
	starts := 0
	s.Subscribe(func(e coding.Event) {
		switch e.Type() {
		case agent.AgentStart:
			starts++
			if starts == 2 {
				before := s.QueuedMessages()
				q := s.TakeQueuedMessages()
				if len(q.Steering) != 1 || len(q.FollowUp) != 1 || !reflect.DeepEqual(before, q) {
					t.Fatal(before, q)
				}
			}
		case agent.AgentEnd:
			if starts == 1 {
				s.Steer(ai.Text("steer"))
				s.FollowUp(ai.Text("later"))
			}
		}
	})
	reply, err := s.Prompt(t.Context(), ai.Text("start"))
	if err != nil || starts != 2 || reply.Text() != "last reply" || len(p.Calls) != 1 || len(s.State().Messages) != 2 {
		t.Fatal(reply, err, starts)
	}
}
