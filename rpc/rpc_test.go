package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
	"github.com/argobell/tovi/coding/session"
	"github.com/argobell/tovi/coding/tools"
)

func newSession(t *testing.T, p ai.Provider, history *session.Session) *coding.AgentSession {
	t.Helper()
	s, err := coding.NewAgentSession(coding.Config{Provider: p, Model: ai.Model{ID: "demo"}, Session: history})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type client struct {
	t   *testing.T
	in  *io.PipeWriter
	out *bufio.Reader
}

func connect(t *testing.T, s *coding.AgentSession) client {
	t.Helper()
	input, stdin := io.Pipe()
	stdout, output := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan error, 1)
	go func() {
		err := Run(ctx, s, input, output)
		output.CloseWithError(err)
		input.Close()
		done <- err
	}()
	t.Cleanup(func() {
		defer cancel()
		stdin.Close()
		stdout.Close()
		if err := <-done; err != nil && !t.Failed() {
			t.Error(err)
		}
	})
	return client{t, stdin, bufio.NewReader(stdout)}
}

func (c client) send(cmd string) {
	c.t.Helper()
	if _, err := fmt.Fprintln(c.in, cmd); err != nil {
		c.t.Fatal(err)
	}
}

func (c client) read(kind string, fields ...string) string {
	c.t.Helper()
	line, err := c.out.ReadString('\n')
	var event struct {
		Type string `json:"type"`
	}
	if err != nil || json.Unmarshal([]byte(line), &event) != nil || event.Type != kind {
		c.t.Fatalf("want %s, got %.256s (%v)", kind, line, err)
	}
	for _, f := range fields {
		if !strings.Contains(line, f) {
			c.t.Fatalf("missing %q in %.256s", f, line)
		}
	}
	return line
}

func answer(text string) ai.FakeResponse {
	return ai.FakeResponse{Events: []ai.StreamEvent{ai.Start{}, ai.TextDelta{Delta: text}, ai.Done{}}}
}

func TestConversation(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("hello"), answer("again")}}
	s := newSession(t, p, nil)
	c := connect(t, s)
	c.send(`{"type":"get_messages"}`)
	c.read("response", `"messages":[]`)
	for _, word := range []string{"hello", "again"} {
		c.send(`{"id":"` + word + `","type":"prompt","message":"say hi"}`)
		c.read("response", `"id":"`+word+`"`, `"command":"prompt"`, `"success":true`)
		c.read("agent_start")
		c.read("turn_start")
		c.read("message_start", `"role":"user"`)
		c.read("message_end", `"text":"say hi"`)
		c.read("message_start", `"role":"assistant"`)
		line := c.read("message_update", `"type":"text_delta"`, `"delta":"`+word+`"`)
		if strings.Contains(line, `"message":`) {
			t.Fatal(line)
		}
		c.read("message_end", `"text":"`+word+`"`)
		c.read("turn_end", `"stopReason":"stop"`)
		c.read("agent_end")
		c.read("agent_settled", `"aborted":false`)
	}
	c.send(`{"id":"state","type":"get_state"}`)
	c.read("response", `"id":"state"`, s.Header().ID, `"messageCount":4`, `"isRunning":false`, `"pendingSteering":0`, `"pendingFollowUp":0`)
	c.send(`{"type":"get_messages"}`)
	history, err := json.Marshal(s.State().Messages)
	if err != nil {
		t.Fatal(err)
	}
	c.read("response", string(history))
	if len(p.Calls) != 2 || len(p.Calls[1].Messages) != 3 {
		t.Fatal(p.Calls)
	}
}

func TestInvalidCommands(t *testing.T) {
	c := connect(t, newSession(t, &ai.FakeProvider{}, nil))
	c.send("\r\n  \r\n{bad}\r\n[]\nnull")
	for range 3 {
		c.read("response", `"command":"parse"`, `"success":false`)
	}
	for _, cmd := range []string{
		`{"id":"x","type":"unknown"}`,
		`{"id":"x","type":"prompt","message":"  "}`,
		`{"id":"x","type":"prompt","message":"see","images":[{}]}`,
		`{"id":"x"}`,
	} {
		c.send(cmd)
		c.read("response", `"id":"x"`, `"success":false`, `"error":`)
	}
	c.send(`{"id":"a","type":"prompt","message":123}`)
	c.read("response", `"id":"a"`, `"command":"prompt"`, `"success":false`)
	c.send(`{"id":123,"type":"prompt","message":"ok"}`)
	if line := c.read("response", `"command":"prompt"`, `"success":false`); strings.Contains(line, `"id":`) {
		t.Fatal(line)
	}
	c.send(`{"type":"abort"}` + "\r")
	c.read("response", `"success":true`)
	c.send(`{"type":"get_state"}`)
	c.read("response", `"isRunning":false`, `"messageCount":0`)
}

func TestStartFailure(t *testing.T) {
	read := tools.Read(t.TempDir())
	s, err := coding.NewAgentSession(coding.Config{
		Provider: &ai.FakeProvider{},
		Model:    ai.Model{ID: "demo"},
		Tools:    []agent.Tool{read, read},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := connect(t, s)
	c.send(`{"id":"a","type":"prompt","message":"start"}`)
	c.read("response", `"id":"a"`, `"success":false`, "duplicate tool")
	c.send(`{"type":"get_state"}`)
	c.read("response", `"isRunning":false`, `"messageCount":0`)
}

func TestToolAndLargeRecords(t *testing.T) {
	dir := t.TempDir()
	image := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("a"), 1<<17)...)
	if err := os.WriteFile(dir+"/test.png", image, 0600); err != nil {
		t.Fatal(err)
	}
	call := ai.ToolCall{ID: "a", Name: "read", Arguments: []byte(`{"path":"test.png"}`)}
	reply := ai.NewAssistantMessage(call)
	reply.StopReason = ai.StopToolUse
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Events: []ai.StreamEvent{ai.Start{}, ai.Done{Message: reply}}}, answer("done")}}
	c := connect(t, newSession(t, p, session.New(dir)))
	message := strings.Repeat("世界\u2028", 12000)
	c.send(`{"type":"prompt","message":"` + message + `"}`)
	c.read("response", `"success":true`)
	for _, kind := range strings.Fields("agent_start turn_start message_start message_end message_start message_end tool_execution_start tool_execution_end message_start") {
		c.read(kind)
	}
	payload := ai.Image(image, "image/png").Data
	c.read("message_end", `"role":"toolResult"`, payload)
	for _, kind := range strings.Fields("turn_end turn_start message_start message_update message_end turn_end agent_end agent_settled") {
		c.read(kind)
	}
	c.send(`{"type":"get_messages"}`)
	c.read("response", payload)
	if p.Calls[0].Messages[0].Text() != message {
		t.Fatal("prompt changed")
	}
}

type waitingProvider struct{}

func (waitingProvider) Stream(ctx context.Context, r ai.Request) iter.Seq2[ai.StreamEvent, error] {
	return func(yield func(ai.StreamEvent, error) bool) {
		<-ctx.Done()
		yield(nil, ctx.Err())
	}
}

func TestAbort(t *testing.T) {
	s := newSession(t, waitingProvider{}, nil)
	c := connect(t, s)
	for _, immediate := range []bool{false, true} {
		request := `{"id":"run","type":"prompt","message":"wait"}`
		const abort = `{"id":"stop","type":"abort"}`
		if immediate {
			request += "\n" + abort
		}
		c.send(request)
		c.read("response", `"id":"run"`, `"success":true`)
		c.read("agent_start")
		if !immediate {
			c.read("turn_start")
			c.read("message_start")
			c.read("message_end")
			c.send(`{"type":"get_state"}`)
			c.read("response", `"isRunning":true`)
			c.send(`{"type":"get_messages"}`)
			c.read("response", `"text":"wait"`)
			c.send(`{"type":"prompt","message":"busy"}`)
			c.read("response", `"success":false`, `already running`)
			c.send(abort)
		}
		var ack, aborted bool
		for {
			line, err := c.out.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(line, `"id":"stop"`) {
				ack = true
			}
			if strings.Contains(line, `"stopReason":"aborted"`) {
				aborted = true
			}
			if strings.Contains(line, `"type":"agent_settled"`) {
				if !ack || !aborted || !strings.Contains(line, `"aborted":true`) || s.State().IsRunning {
					t.Fatal(line)
				}
				break
			}
		}
	}
}

func TestRunFailure(t *testing.T) {
	for _, persist := range []bool{false, true} {
		history := session.New(t.TempDir())
		want := "offline"
		if persist {
			dir := t.TempDir()
			var err error
			history, err = session.Create(dir, dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dir+"/"+history.Header().ID+".jsonl", []byte("existing"), 0600); err != nil {
				t.Fatal(err)
			}
			want = `"error":`
		}
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Err: errors.New("offline")}}}
		c := connect(t, newSession(t, p, history))
		c.send(`{"type":"prompt","message":"start"}`)
		for _, kind := range strings.Fields("response agent_start turn_start message_start message_end message_start message_end turn_end agent_end") {
			c.read(kind)
		}
		c.read("agent_settled", want, `"aborted":false`)
		c.send(`{"type":"get_state"}`)
		if persist {
			c.read("response", `"messageCount":0`)
		} else {
			c.read("response", `"errorMessage":"offline"`)
		}
	}
}

func TestShutdown(t *testing.T) {
	s := newSession(t, waitingProvider{}, nil)
	c := connect(t, s)
	c.send(`{"type":"prompt","message":"wait"}`)
	c.read("response")
	c.in.Close()
	if _, err := io.Copy(io.Discard, c.out); err != nil || s.State().IsRunning {
		t.Fatalf("shutdown: %v", err)
	}
}

func TestTransportErrors(t *testing.T) {
	s := newSession(t, waitingProvider{}, nil)
	fault := errors.New("input failure")
	if err := Run(t.Context(), s, iotest.ErrReader(fault), io.Discard); err != fault {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r, w := io.Pipe()
	defer w.Close()
	go fmt.Fprintln(w, `{"type":"prompt","message":"test"}`)
	out, writer := io.Pipe()
	out.Close()
	if err := Run(ctx, s, r, writer); err != io.ErrClosedPipe || s.State().IsRunning {
		t.Fatal(err)
	}
}

func TestInterrupt(t *testing.T) {
	s := newSession(t, waitingProvider{}, nil)
	in, stdin := io.Pipe()
	stdout, out := io.Pipe()
	defer stdin.Close()
	defer stdout.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		err := Run(ctx, s, in, out)
		out.CloseWithError(err)
		done <- err
	}()
	c := client{t, stdin, bufio.NewReader(stdout)}
	c.send(`{"type":"prompt","message":"wait"}`)
	for _, kind := range strings.Fields("response agent_start turn_start message_start message_end") {
		c.read(kind)
	}
	cancel()
	if err := <-done; err != context.Canceled || s.State().IsRunning {
		t.Fatalf("interrupt: %v", err)
	}
}

func (c client) request(cmd string, ok bool) {
	c.t.Helper()
	c.send(cmd)
	req := parseCommand([]byte(cmd))
	var reply response
	if err := json.Unmarshal([]byte(c.read("response")), &reply); err != nil {
		c.t.Fatal(err)
	}
	if reply.ID == nil || *reply.ID != *req.ID || reply.Command != req.Type || reply.Success != ok || (reply.Error == "") != ok {
		c.t.Fatalf("command %s: %+v", cmd, reply)
	}
}

func TestQueueControl(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("first"), answer("second")}}
	c := connect(t, newSession(t, p, nil))
	c.request(`{"type":"continue","id":"empty"}`, false)
	c.request(`{"type":"steer","id":"bad","message":" "}`, false)
	c.request(`{"type":"follow_up","id":"bad","message":"ok","images":[{}]}`, false)
	c.request(`{"type":"steer","id":"a","message":"ignore"}`, true)
	c.request(`{"type":"follow_up","id":"b","message":"ignore"}`, true)
	c.request(`{"type":"continue","id":"still-empty"}`, false)
	c.send(`{"type":"get_state"}`)
	c.read("response", `"isRunning":false`, `"messageCount":0`, `"pendingSteering":1`, `"pendingFollowUp":1`)
	c.request(`{"type":"clear_queue","id":"clear"}`, true)
	c.request(`{"type":"clear_queue","id":"again"}`, true)
	c.send(`{"type":"get_state"}`)
	c.read("response", `"pendingSteering":0`, `"pendingFollowUp":0`)
	c.request(`{"type":"prompt","id":"p","message":"start"}`, true)
	c.readRun("start", "first")
	c.read("agent_settled", `"aborted":false`)
	c.request(`{"type":"continue","id":"none"}`, false)
	c.request(`{"type":"follow_up","id":"later","message":"next"}`, true)
	c.send(`{"type":"get_messages"}`)
	if line := c.read("response", `"text":"first"`); strings.Contains(line, "next") {
		t.Fatal(line)
	}
	c.request(`{"type":"continue","id":"resume"}`, true)
	c.readRun("next", "second")
	c.read("agent_settled", `"aborted":false`)
	if len(p.Calls) != 2 || len(p.Calls[1].Messages) != 3 {
		t.Fatal(p.Calls)
	}
}

func (c client) readRun(user, assistant string) {
	c.t.Helper()
	c.read("agent_start")
	c.read("turn_start")
	c.read("message_start")
	c.read("message_end", `"text":"`+user+`"`)
	c.read("message_start")
	c.read("message_update")
	c.read("message_end", `"text":"`+assistant+`"`)
	c.read("turn_end")
	c.read("agent_end")
}

func TestLateFollowUp(t *testing.T) {
	for _, abort := range []bool{false, true} {
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("first"), answer("second")}}
		s := newSession(t, p, nil)
		c := connect(t, s)
		c.request(`{"type":"prompt","id":"p","message":"start"}`, true)
		c.read("agent_start")
		func() {
			release := make(chan struct{})
			defer close(release)
			unsubscribe := s.Subscribe(func(e coding.Event) {
				if e.Type() == agent.AgentEnd {
					<-release
				}
			})
			defer unsubscribe()
			for _, kind := range strings.Fields("turn_start message_start message_end message_start message_update message_end turn_end agent_end") {
				c.read(kind)
			}
			c.request(`{"type":"follow_up","id":"a","message":"next"}`, true)
			c.request(`{"type":"continue","id":"busy"}`, false)
			c.send(`{"type":"get_state"}`)
			c.read("response", `"isRunning":true`, `"pendingFollowUp":1`)
			if abort {
				c.request(`{"type":"abort","id":"stop"}`, true)
			}
		}()
		if abort {
			c.read("agent_settled", `"aborted":true`)
			c.send(`{"type":"get_state"}`)
			c.read("response", `"isRunning":false`, `"pendingFollowUp":1`)
			c.request(`{"type":"continue","id":"resume"}`, true)
		}
		c.readRun("next", "second")
		c.read("agent_settled", `"aborted":false`)
		c.send(`{"type":"get_state"}`)
		c.read("response", `"messageCount":4`, `"pendingFollowUp":0`, `"isRunning":false`)
	}
}

func TestClearAutomaticContinuation(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("first")}}
	s := newSession(t, p, nil)
	c := connect(t, s)
	c.request(`{"type":"prompt","id":"p","message":"start"}`, true)
	c.read("agent_start")
	func() {
		release := make(chan struct{})
		defer close(release)
		unsubscribe := s.Subscribe(func(e coding.Event) {
			switch e.Type() {
			case agent.AgentEnd:
				s.FollowUp(ai.Text("discard"))
			case agent.AgentStart:
				<-release
			}
		})
		defer unsubscribe()
		for _, kind := range strings.Fields("turn_start message_start message_end message_start message_update message_end turn_end agent_end agent_start") {
			c.read(kind)
		}
		c.request(`{"type":"clear_queue","id":"clear"}`, true)
	}()
	c.read("agent_end")
	if line := c.read("agent_settled", `"aborted":false`); strings.Contains(line, `"error":`) {
		t.Fatal(line)
	}
	c.send(`{"type":"get_state"}`)
	if line := c.read("response", `"messageCount":2`, `"pendingFollowUp":0`); strings.Contains(line, `"errorMessage":`) {
		t.Fatal(line)
	}
	c.request(`{"type":"continue","id":"empty"}`, false)
}

func TestQueueDuringTools(t *testing.T) {
	tool := ai.NewAssistantMessage(ai.ToolCall{ID: "a", Name: "read", Arguments: []byte(`{"path":"missing"}`)})
	tool.StopReason = ai.StopToolUse
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{
		{Events: []ai.StreamEvent{ai.Start{}, ai.Done{Message: tool}}}, answer("one"), answer("two"), answer("three"),
	}}
	s := newSession(t, p, session.New(t.TempDir()))
	c := connect(t, s)
	c.request(`{"type":"prompt","id":"run","message":"start"}`, true)
	c.read("agent_start")
	release := make(chan struct{})
	s.Subscribe(func(e coding.Event) {
		if e.Type() == agent.ToolExecutionStart {
			<-release
		}
	})
	for _, kind := range strings.Fields("turn_start message_start message_end message_start message_end tool_execution_start") {
		c.read(kind)
	}
	func() {
		defer close(release)
		c.request(`{"type":"follow_up","id":"drop","message":"discard"}`, true)
		c.request(`{"type":"clear_queue","id":"clear"}`, true)
		c.request(`{"type":"follow_up","id":"a","message":"last"}`, true)
		c.request(`{"type":"steer","id":"b","message":"first"}`, true)
		c.request(`{"type":"steer","id":"c","message":"second"}`, true)
		c.send(`{"type":"get_state"}`)
		c.read("response", `"pendingSteering":2`, `"pendingFollowUp":1`, `"messageCount":2`)
	}()
	for _, kind := range strings.Fields("tool_execution_end message_start message_end turn_end") {
		c.read(kind)
	}
	for _, text := range []string{"first", "second", "last"} {
		c.read("turn_start")
		c.read("message_start")
		c.read("message_end", `"text":"`+text+`"`)
		for _, kind := range strings.Fields("message_start message_update message_end turn_end") {
			c.read(kind)
		}
	}
	c.read("agent_end")
	c.read("agent_settled", `"aborted":false`)
	if len(p.Calls) != 4 {
		t.Fatal(p.Calls)
	}
}

func TestContinueHistory(t *testing.T) {
	for _, msg := range []ai.Message{
		ai.NewUserMessage(ai.Text("start")),
		ai.NewToolResultMessage("call", "read", ai.Text("done")),
	} {
		history := session.New(t.TempDir())
		if _, err := history.AppendMessage(msg); err != nil {
			t.Fatal(err)
		}
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("ok")}}
		c := connect(t, newSession(t, p, history))
		c.request(`{"type":"continue","id":"run"}`, true)
		for _, kind := range strings.Fields("agent_start turn_start message_start message_update message_end turn_end agent_end agent_settled") {
			c.read(kind)
		}
		if len(p.Calls) != 1 || len(p.Calls[0].Messages) != 1 {
			t.Fatal(p.Calls)
		}
	}
}
