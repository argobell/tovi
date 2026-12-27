package tui

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"iter"
	"os"
	"path/filepath"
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
	m.send = func(msg tea.Msg) {
		select {
		case ch <- msg:
		case <-ctx.Done():
		}
	}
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

func awaitStart(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("task did not start")
	}
}

func TestCancellation(t *testing.T) {
	for _, wait := range []bool{false, true} {
		p := blockingProvider{make(chan struct{})}
		m, ch := testModel(t, p, "")
		m.Update(tea.PasteMsg{Content: "stop"})
		m.Update(key(tea.KeyEnter))
		if wait {
			awaitStart(t, p.started)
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

func alt(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code, Mod: tea.ModAlt} }

func submit(m *model, text string, k tea.KeyPressMsg) {
	m.Update(tea.PasteMsg{Content: text})
	m.Update(k)
}

func TestContinueAfterCancel(t *testing.T) {
	p := blockingProvider{make(chan struct{})}
	m, ch := testModel(t, p, "stop")
	awaitStart(t, p.started)
	submit(m, "later", alt(tea.KeyEnter))
	submit(m, "now", key(tea.KeyEnter))
	m.Update(key(tea.KeyEsc))
	settle(t, m, ch)
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "enter continue") || strings.Index(view, "now") < 0 || strings.Index(view, "now") >= strings.Index(view, "later") {
		t.Fatal(view)
	}
	if strings.Contains(m.transcript.plain(), "later") {
		t.Fatal("queue leaked into transcript")
	}
	m.Update(key(tea.KeyEnter))
	settle(t, m, ch)
	if got := m.transcript.plain(); got != "> stop\n> now\nrecovered\n> later\nrecovered\n" {
		t.Fatal(got)
	}
	if state := m.session.State(); state.PendingSteering+state.PendingFollowUp != 0 || state.IsRunning {
		t.Fatal(state)
	}
	m.Update(key(tea.KeyEnter))
	if m.cancel != nil {
		t.Fatal("empty enter retried the last answer")
	}
}

func TestRestoreQueue(t *testing.T) {
	p := blockingProvider{make(chan struct{})}
	m, ch := testModel(t, p, "stop")
	awaitStart(t, p.started)
	large := strings.Repeat("func main() {}\n", 100) + "\tgo test"
	submit(m, large, alt(tea.KeyEnter))
	for _, s := range []string{"one", "two", "three", "four"} {
		submit(m, s, key(tea.KeyEnter))
	}
	m.Update(tea.PasteMsg{Content: "draft\t!"})
	view := ansi.Strip(m.View().Content)
	if strings.Count(view, "Steer  ") != 3 || !strings.Contains(view, "+2 more") || strings.Contains(view, "four") {
		t.Fatal(view)
	}
	for _, height := range []int{12, 7, 4, 2, 1, 24} {
		m.Update(tea.WindowSizeMsg{Width: 24, Height: height})
		v := m.View()
		if len(strings.Split(v.Content, "\n")) != height || v.Cursor.Y < 0 || v.Cursor.Y >= height {
			t.Fatal(height, v)
		}
	}
	m.Update(key(tea.KeyEsc))
	settle(t, m, ch)
	m.Update(alt(tea.KeyUp))
	want := "one\n\ntwo\n\nthree\n\nfour\n\n" + large + "\n\ndraft\t!"
	if got := m.editor.text(); got != want || m.editor.position() != m.editor.Length() {
		t.Fatal(got)
	}
	m.Update(alt(tea.KeyUp))
	if m.editor.text() != want || m.session.State().PendingFollowUp != 0 || m.session.State().PendingSteering != 0 {
		t.Fatal("restore duplicated input")
	}
	m.Update(key(tea.KeyEnter))
	settle(t, m, ch)
	if strings.Count(m.transcript.plain(), want) != 1 {
		t.Fatal(m.transcript.plain())
	}
}

func TestQueueControls(t *testing.T) {
	t.Setenv("WSL_DISTRO_NAME", "test")
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	submit(m, "later", ctrl('q'))
	m.Update(key(tea.KeyEnter))
	if m.cancel != nil || m.session.State().PendingFollowUp != 1 {
		t.Fatal("started an empty session")
	}
	m.Update(alt('q'))
	if m.editor.text() != "later" {
		t.Fatal("WSL recovery")
	}
	m.Update(alt(tea.KeyEnter))
	m.Update(tea.PasteMsg{Content: "draft"})
	m.Update(ctrl('u'))
	if m.editor.text() != "" || m.session.State().PendingFollowUp != 1 {
		t.Fatal("cleared queue instead of draft")
	}
	m.Update(ctrl('u'))
	if m.session.State().PendingFollowUp != 0 || strings.Contains(m.View().Content, "later") {
		t.Fatal("queue still visible")
	}
	m.Update(tea.PasteMsg{Content: "keep me"})
	m.Update(ctrl('/'))
	if !strings.Contains(ansi.Strip(m.View().Content), "Keyboard shortcuts") {
		t.Fatal(m.View().Content)
	}
	m.Update(tea.WindowSizeMsg{Width: 36, Height: 8})
	m.Update(key(tea.KeyPgDown))
	if m.helpOffset == 0 || strings.Contains(m.View().Content, "Send or steer") {
		t.Fatal(m.View().Content)
	}
	m.Update(key(tea.KeyEsc))
	if m.editor.text() != "keep me" || strings.Contains(m.View().Content, "Keyboard shortcuts") {
		t.Fatal(m.View().Content)
	}
}

func TestSteerDuringToolBatch(t *testing.T) {
	p := withCalls(call("a", "read", `{"path":"."}`), call("b", "read", `{"path":"."}`))
	p.Responses = append(p.Responses, ai.FakeResponse{Events: []ai.StreamEvent{ai.TextDelta{Delta: "summary"}, ai.Done{}}})
	m, ch := testModel(t, p, "")
	started, release := make(chan struct{}), make(chan struct{})
	defer m.session.Subscribe(func(ev coding.Event) {
		if e, ok := ev.(agent.ToolExecutionStartEvent); ok && e.ToolCallID == "a" {
			close(started)
			select {
			case <-release:
			case <-m.ctx.Done():
			}
		}
	})()
	submit(m, "start", key(tea.KeyEnter))
	awaitStart(t, started)
	submit(m, "later", alt(tea.KeyEnter))
	submit(m, "now", key(tea.KeyEnter))
	close(release)
	settle(t, m, ch)
	if len(p.Calls) != 3 {
		t.Fatal(len(p.Calls))
	}
	h := p.Calls[2].Messages
	if len(h) != 7 || h[3].Role() != ai.ToolResult || h[4].Text() != "now" || h[5].Text() != "finished" || h[6].Text() != "later" {
		t.Fatal(h)
	}
	if got := m.transcript.plain(); !strings.HasSuffix(got, "> now\nfinished\n> later\nsummary\n") {
		t.Fatal(got)
	}
}

func TestClearDuringContinuation(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Events: []ai.StreamEvent{
		ai.TextDelta{Delta: "last reply"}, ai.Done{},
	}}}}
	m, ch := testModel(t, p, "")
	started, release := make(chan struct{}), make(chan struct{})
	starts := 0
	defer m.session.Subscribe(func(ev coding.Event) {
		switch ev.Type() {
		case agent.AgentStart:
			starts++
			if starts == 2 {
				close(started)
				select {
				case <-release:
				case <-m.ctx.Done():
				}
			}
		case agent.AgentEnd:
			if starts == 1 {
				m.session.FollowUp(ai.Text("late"))
			}
		}
	})()
	submit(m, "start", key(tea.KeyEnter))
	awaitStart(t, started)
	m.Update(ctrl('u'))
	close(release)
	settle(t, m, ch)
	if len(p.Calls) != 1 || m.pending != 0 || m.transcript.plain() != "> start\nlast reply\n" {
		t.Fatal(m.transcript.plain())
	}
}

func TestRestoreWhileBrowsing(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	submit(m, "later", alt(tea.KeyEnter))
	m.Update(tea.PasteMsg{Content: "my draft\t!"})
	m.Update(key(tea.KeyUp))
	if m.editor.text() != "later" {
		t.Fatal("not browsing history")
	}
	m.Update(alt(tea.KeyUp))
	if got := m.editor.text(); got != "later\n\nmy draft\t!" {
		t.Fatalf("restored %q", got)
	}
}

func TestRestoreWithImage(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	img := ai.Image([]byte("image"), "image/png")
	m.session.Steer(ai.Text("first"))
	m.session.FollowUp(ai.Text("describe"), &img)
	m.Update(tea.PasteMsg{Content: "draft"})
	m.Update(alt(tea.KeyUp))
	q := m.session.QueuedMessages()
	if len(q.Steering) != 1 || len(q.FollowUp) != 1 || m.editor.text() != "draft" ||
		q.FollowUp[0].(ai.UserMessage).Content[1] != &img || !strings.Contains(m.notice, "image") {
		t.Fatal(q, m.editor.text(), m.notice)
	}
}

func TestRestoreTemplate(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{
		{Events: []ai.StreamEvent{ai.TextDelta{Delta: "ok"}, ai.Done{}}},
		{Events: []ai.StreamEvent{ai.TextDelta{Delta: "ok"}, ai.Done{}}},
	}}
	m, ch := testModel(t, p, "")
	dir := t.TempDir()
	for name, text := range map[string]string{"first": "/second", "second": "twice", "new": "new prompt"} {
		if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := coding.NewAgentSession(coding.Config{Provider: p, Model: ai.Model{ID: "demo"}, CWD: dir, PromptsDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m.session = s
	submit(m, "x", alt(tea.KeyEnter))
	submit(m, "/first", alt(tea.KeyEnter))
	m.Update(alt(tea.KeyUp))
	m.Update(key(tea.KeyHome))
	for range 3 {
		m.Update(key(tea.KeyBackspace))
	}
	if m.editor.text() != "/second" {
		t.Fatal(m.editor.text())
	}
	m.Update(key(tea.KeyEnter))
	settle(t, m, ch)
	m.Update(key(tea.KeyUp))
	m.Update(ctrl('g'))
	submit(m, "/new", key(tea.KeyEnter))
	settle(t, m, ch)
	if len(p.Calls) != 2 {
		t.Fatal(len(p.Calls))
	}
	if got := p.Calls[0].Messages[0].Text(); got != "/second" {
		t.Fatalf("expanded restored template again: %q", got)
	}
	if got := p.Calls[1].Messages[2].Text(); got != "new prompt" {
		t.Fatalf("new template was not expanded: %q", got)
	}
}

func TestQueuePreview(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	text := strings.Repeat("你好 🦊\t", 10000)
	submit(m, text, alt(tea.KeyEnter))
	for _, w := range []int{22, 120, 40} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		line := ansi.Strip(m.previews[0])
		if !strings.Contains(line, "你好") || !strings.HasSuffix(line, "...") || strings.Contains(line, "�") || ansi.StringWidth(line) > w-2*m.padding() {
			t.Fatal(w, line)
		}
	}
	m.Update(alt(tea.KeyUp))
	if m.editor.text() != text {
		t.Fatal("preview truncated recovered text")
	}
}
