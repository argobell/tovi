package tui

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"iter"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
)

func testModel(t *testing.T, provider ai.Provider, prompt string, tools ...agent.Tool) (*model, chan tea.Msg) {
	t.Helper()
	s, err := coding.NewAgentSession(coding.Config{Model: ai.Model{ID: "demo"}, Provider: provider, CWD: t.TempDir(), Tools: tools})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	m := newModel(ctx, s, Options{Version: "0.0.3", Model: "demo", Prompt: prompt})
	ch := make(chan tea.Msg, 16)
	m.send = func(msg tea.Msg) { ch <- msg }
	t.Cleanup(func() { cancel(); m.work.Wait() })
	m.Init()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return m, ch
}

func settle(t *testing.T, m *model, ch chan tea.Msg) {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for m.cancel != nil {
		select {
		case msg := <-ch:
			m.Update(msg)
		case <-timeout:
			t.Fatal("task did not settle")
		}
	}
}

func TestConversation(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{
		{Events: []ai.StreamEvent{ai.ThinkingDelta{Delta: "hidden"}, ai.TextDelta{Delta: "answer one"}, ai.Done{}}},
		{Err: errors.New("provider offline")},
		{Events: []ai.StreamEvent{ai.TextDelta{Delta: "answer two"}, ai.Done{}}},
	}}
	m, ch := testModel(t, p, "first")
	large := strings.Repeat("func foo() {}\n", 100) + "\tend"
	m.Update(tea.PasteMsg{Content: large})
	m.Update(key(tea.KeyEnter))
	settle(t, m, ch)
	if got := m.editor.text(); got != large {
		t.Fatal(got)
	}
	m.Update(key(tea.KeyEnter))
	settle(t, m, ch)
	if !strings.Contains(ansi.Strip(m.View().Content), "provider offline") {
		t.Fatal(m.View().Content)
	}
	m.Update(tea.PasteMsg{Content: "try again"})
	m.Update(key(tea.KeyEnter))
	settle(t, m, ch)
	if len(p.Calls) != 3 || len(p.Calls[1].Messages) != 3 || p.Calls[1].Messages[2].Text() != large {
		t.Fatal(p.Calls)
	}
	m.Update(tea.PasteMsg{Content: "secret draft"})
	got := m.transcript.plain()
	for _, s := range []string{"first", "answer one", "try again", "answer two"} {
		if strings.Count(got, s) != 1 {
			t.Fatalf("%q in %q", s, got)
		}
	}
	for _, s := range []string{"hidden", "secret draft", "provider offline", "\x1b"} {
		if strings.Contains(got, s) {
			t.Fatalf("%q in %q", s, got)
		}
	}
}

type blockingProvider struct{ started chan struct{} }

func (p blockingProvider) Stream(ctx context.Context, req ai.Request) iter.Seq2[ai.StreamEvent, error] {
	return func(yield func(ai.StreamEvent, error) bool) {
		if req.Messages[len(req.Messages)-1].Text() == "stop" {
			close(p.started)
			<-ctx.Done()
			yield(nil, ctx.Err())
			return
		}
		yield(ai.Done{Message: ai.NewAssistantMessage(ai.Text("recovered"))}, nil)
	}
}

func TestCancellation(t *testing.T) {
	for _, wait := range []bool{false, true} {
		p := blockingProvider{make(chan struct{})}
		m, ch := testModel(t, p, "")
		m.Update(tea.PasteMsg{Content: "stop"})
		m.Update(key(tea.KeyEnter))
		if wait {
			select {
			case <-p.started:
			case <-time.After(3 * time.Second):
				t.Fatal("prompt did not start")
			}
		}
		m.Update(key(tea.KeyEsc))
		m.Update(tea.PasteMsg{Content: "next"})
		m.Update(key(tea.KeyEnter))
		settle(t, m, ch)
		if m.editor.text() != "next" || m.session.State().IsRunning || !strings.Contains(m.View().Content, "Interrupted") {
			t.Fatal("lost draft or still running")
		}
		m.Update(key(tea.KeyEnter))
		settle(t, m, ch)
		if !strings.Contains(m.transcript.plain(), "recovered") {
			t.Fatal(m.transcript.plain())
		}
	}
}

func TestRun(t *testing.T) {
	p := blockingProvider{make(chan struct{})}
	s, err := coding.NewAgentSession(coding.Config{Provider: p, Model: ai.Model{ID: "demo"}, CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var out bytes.Buffer
	err = Run(ctx, s, strings.NewReader("\x03\x03"), &out, Options{Prompt: "stop"})
	if err != nil || s.State().IsRunning || !strings.HasSuffix(out.String(), "> stop\n") {
		t.Fatalf("shutdown: %v, %q", err, out.String())
	}
}

func TestLayout(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("LC_ALL", "en_US.UTF-8")
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	if m.transcript.plain() != "" {
		t.Fatal("empty transcript")
	}
	for _, s := range []string{"▄██▄▄", "v0.0.3", "From intent to code.", "demo", "↑— ↓—", "enter send"} {
		if !strings.Contains(m.View().Content, s) {
			t.Fatalf("missing %q in %q", s, m.View().Content)
		}
	}
	m.Update(tea.PasteMsg{Content: strings.Repeat("你好🦊", 20)})
	for _, size := range [][2]int{{120, 30}, {80, 24}, {22, 8}, {12, 3}, {4, 1}, {80, 12}} {
		w, h := size[0], size[1]
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		v := m.View()
		if !v.AltScreen || v.Cursor == nil || v.Cursor.X < 0 || v.Cursor.X >= w || v.Cursor.Y < 0 || v.Cursor.Y >= h || strings.Contains(v.Content, "\x1b") {
			t.Fatalf("%v: cursor %v, view %q", size, v.Cursor, v.Content)
		}
		lines := strings.Split(v.Content, "\n")
		if len(lines) != h {
			t.Fatalf("%v: %d lines", size, len(lines))
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > w {
				t.Fatalf("%v: %q", size, line)
			}
		}
	}
}

func TestQuit(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(tea.PasteMsg{Content: "draft"})
	m.Update(ctrl('c'))
	if m.editor.Value() != "" {
		t.Fatal("draft not cleared")
	}
	_, cmd := m.Update(ctrl('c'))
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("expected quit")
	}
}

func TestSafeOutput(t *testing.T) {
	s := clean("ok\x1b[31m!\x1b[0m\x1b]52;c;payload\a\x00\r\n你好")
	if s != "ok!\n你好" {
		t.Fatalf("%q", s)
	}
}

func TestToolTranscript(t *testing.T) {
	call := ai.ToolCall{ID: "1", Name: "read", Arguments: []byte(`{"path":"."}`)}
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{
		{Events: []ai.StreamEvent{ai.ToolCallEnd{Call: call}, ai.Done{Message: ai.AssistantMessage{StopReason: ai.StopToolUse}}}},
		{Events: []ai.StreamEvent{ai.TextDelta{Delta: "done"}, ai.Done{}}},
	}}
	m, ch := testModel(t, p, "list")
	settle(t, m, ch)
	if got := m.transcript.plain(); got != "> list\n  [ok] Read  .\ndone\n" {
		t.Fatal(got)
	}
}

func TestFallback(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	t.Setenv("NO_COLOR", "1")
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	got := m.View().Content
	if !strings.Contains(got, "tovi  v") || strings.ContainsAny(got, "▄⎇❯") {
		t.Fatal(got)
	}
}

func TestColors(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	dark := m.View().Content
	m.Update(tea.BackgroundColorMsg{Color: color.White})
	light := m.View().Content
	if light == dark || ansi.Strip(light) != ansi.Strip(dark) {
		t.Fatal("expected the same layout with different colors")
	}
	m.Update(tea.WindowSizeMsg{Width: 22, Height: 12})
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "tovi  v") || strings.Contains(got, "shift+") {
		t.Fatal(got)
	}
}

func TestEditorCache(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(tea.PasteMsg{Content: "abc"})
	v := m.View()
	m.Update(entry{role: ai.Assistant, text: "reply"})
	if m.View().Cursor.Position != v.Cursor.Position {
		t.Fatal("cursor moved")
	}
	m.Update(key(tea.KeyLeft))
	if m.View().Cursor.X != v.Cursor.X-1 {
		t.Fatal("cursor stayed in place")
	}
	m.Update(ctrl('c'))
	m.Update(tea.WindowSizeMsg{Width: 3, Height: 5})
	m.Update(tea.PasteMsg{Content: "x"})
	if !strings.Contains(m.View().Content, "x") {
		t.Fatal(m.View().Content)
	}
}
