package tui

import (
	"context"
	"iter"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
	"github.com/argobell/tovi/coding/session"
)

type pausedProvider struct{ resume chan struct{} }

func (p pausedProvider) Stream(ctx context.Context, _ ai.Request) iter.Seq2[ai.StreamEvent, error] {
	return func(yield func(ai.StreamEvent, error) bool) {
		m := ai.NewAssistantMessage()
		yield(ai.Start{Partial: &m}, nil)
		m.Content = append(m.Content, ai.Text("preview"))
		for _, s := range []string{"pre", "view"} {
			yield(ai.TextDelta{Partial: &m, Delta: s}, nil)
		}
		select {
		case <-ctx.Done():
			yield(nil, ctx.Err())
		case <-p.resume:
			m.Content[0] = ai.Text("final")
			m.Usage = &ai.Usage{Input: 20, Output: 5}
			yield(ai.Done{Message: m}, nil)
		}
	}
}

func TestStream(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		p := pausedProvider{make(chan struct{})}
		m, ch := testModel(t, p, "test")
		m.Update(tea.PasteMsg{Content: "草稿🦊"})
		cursor := m.View().Cursor.Position
		timeout := time.After(2 * time.Second)
		for !strings.Contains(m.View().Content, "preview") {
			select {
			case msg := <-ch:
				m.Update(msg)
			case <-timeout:
				t.Fatal("missing live text")
			}
		}
		if m.View().Cursor.Position != cursor || m.editor.text() != "草稿🦊" {
			t.Fatal("stream moved the editor")
		}
		want := "final"
		if cancel {
			m.Update(key(tea.KeyEsc))
			want = "preview"
		} else {
			close(p.resume)
		}
		settle(t, m, ch)
		if got := m.transcript.plain(); got != "> test\n"+want+"\n" {
			t.Fatal(got)
		}
		if cancel && m.transcript.usage != nil {
			t.Fatal("interrupted reply added usage")
		}
		if !cancel && (m.transcript.usage == nil || m.transcript.usage.Input != 20 || m.transcript.usage.Output != 5) {
			t.Fatal("missing final usage")
		}
		v := ansi.Strip(m.View().Content)
		if strings.Count(v, want) != 1 || (!cancel && strings.Contains(v, "preview")) {
			t.Fatal(v)
		}
	}
}

func TestFormattedReply(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	t.Setenv("TERM", "xterm-256color")
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	body := "## Title\n- **bold** and `code`\n1. [link](url)\n```go\n\tprintln(\"**raw**\")"
	m.Update(preview{entry{role: ai.Assistant, text: body}})
	got := ansi.Strip(m.View().Content)
	for _, want := range []string{"Title", "• bold and code", "1. [link](url)", "go", "    println(\"**raw**\")"} {
		if !strings.Contains(got, want) {
			t.Fatal(want, got)
		}
	}
	m.Update(entry{role: ai.Assistant, text: body + "\n```\n**unfinished"})
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "**unfinished") || strings.Contains(got, "## Title") {
		t.Fatal(got)
	}
	if !strings.Contains(m.transcript.plain(), body) {
		t.Fatal("exit transcript lost source text")
	}
}

func TestThinkingAndUsage(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	t.Setenv("TERM", "xterm-256color")
	history := session.New(t.TempDir())
	first := ai.NewAssistantMessage(ai.Text("old"))
	first.Usage = &ai.Usage{Input: 1100, Output: 3, CacheRead: 900}
	for _, msg := range []ai.Message{ai.NewUserMessage(ai.Image([]byte("image"), "image/png")), first} {
		if _, err := history.AppendMessage(msg); err != nil {
			t.Fatal(err)
		}
	}
	s, err := coding.NewAgentSession(coding.Config{Provider: &ai.FakeProvider{}, Session: history, Model: ai.Model{ID: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(t.Context(), s, Options{})
	m.Update(tea.WindowSizeMsg{Width: 85, Height: 25})
	if !strings.Contains(ansi.Strip(m.View().Content), "↑1.1k ↓3") {
		t.Fatal(m.View().Content)
	}
	reply := ai.NewAssistantMessage(
		&ai.ThinkingContent{Thinking: "visible", ThinkingSignature: "metadata"},
		ai.ThinkingContent{Redacted: true, Thinking: "private"},
		ai.Text("\x1b]52;c;payload\aOK"),
	)
	reply.Usage = &ai.Usage{Input: 100, Output: 2}
	stream := stream{send: func(msg tea.Msg) { m.Update(msg) }}
	stream.event(agent.MessageEndEvent{Message: reply})
	stream.event(agent.MessageEndEvent{Message: ai.NewAssistantMessage(ai.Text("no usage"))})
	if strings.Contains(m.View().Content, "visible") {
		t.Fatal("thought expanded by default")
	}
	m.Update(ctrl('t'))
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "visible") || !strings.Contains(v, "↑1.2k ↓5") || !strings.Contains(v, "OK") {
		t.Fatal(v)
	}
	for _, s := range []string{"private", "metadata", "payload", "aW1hZ2U="} {
		if strings.Contains(v+m.transcript.plain(), s) {
			t.Fatal(s)
		}
	}
	m.Update(ctrl('t'))
	if strings.Contains(m.View().Content+m.transcript.plain(), "visible") {
		t.Fatal("thought leaked")
	}
}

func TestUsageAcrossLoops(t *testing.T) {
	reply := func(text string, reason ai.StopReason, blocks ...ai.AssistantContent) ai.FakeResponse {
		m := ai.NewAssistantMessage(append([]ai.AssistantContent{ai.Text(text)}, blocks...)...)
		m.Usage = &ai.Usage{Input: 100, Output: 10, CacheRead: 20}
		m.StopReason = reason
		return ai.FakeResponse{Events: []ai.StreamEvent{ai.Done{Message: m}}}
	}
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{
		reply("checking", ai.StopToolUse, ai.ToolCall{ID: "read", Name: "read", Arguments: []byte(`{"path":"."}`)}),
		reply("checked", ai.StopNormal), reply("summary", ai.StopLength),
	}}
	m, ch := testModel(t, p, "")
	queued := false
	unsubscribe := m.session.Subscribe(func(event coding.Event) {
		if event.Type() == agent.AgentEnd && !queued {
			queued = true
			m.session.FollowUp(ai.Text("continue"))
		}
	})
	defer unsubscribe()
	m.start("start")
	settle(t, m, ch)
	m.Update(ctrl('t'))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	v := ansi.Strip(m.View().Content)
	if len(p.Calls) != 3 || !strings.Contains(v, "summary") || !strings.Contains(v, "truncated") {
		t.Fatal(v)
	}
	if u := m.transcript.usage; u == nil || u.Input != 300 || u.Output != 30 {
		t.Fatal(u)
	}
}

func TestTokenLabels(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1k", 12400: "12.4k", 999999: "1m", 1654321: "1.7m"} {
		if got := tokens(n); got != want {
			t.Errorf("%d: %q", n, got)
		}
	}
}

func TestRedactedStream(t *testing.T) {
	ch := make(chan tea.Msg, 4)
	s := stream{send: func(msg tea.Msg) { ch <- msg }, began: time.Now().Add(-time.Second)}
	redacted := ai.NewAssistantMessage(ai.ThinkingContent{Thinking: "redacted", Redacted: true})
	s.event(agent.MessageUpdateEvent{Message: &redacted, Event: ai.ThinkingDelta{Delta: "redacted"}})
	s.event(agent.MessageUpdateEvent{Event: ai.ThinkingDelta{Delta: "visible", ThinkingSignature: "signature"}})
	s.event(agent.MessageUpdateEvent{Event: ai.TextDelta{Delta: "hello"}})
	timeout := time.After(2 * time.Second)
	for {
		select {
		case msg := <-ch:
			p := msg.(preview)
			if p.thinking != "visible" {
				t.Fatal("unexpected thinking content")
			}
			if p.text == "hello" && p.elapsed > 0 {
				return
			}
		case <-timeout:
			t.Fatal("no complete preview")
		}
	}
}

func TestSubmittedPrompt(t *testing.T) {
	var prompts []string
	s := stream{prompt: "/review", send: func(msg tea.Msg) { prompts = append(prompts, msg.(entry).text) }}
	s.event(agent.MessageEndEvent{Message: ai.NewUserMessage(ai.Text("expanded prompt"))})
	s.event(agent.MessageEndEvent{Message: ai.NewUserMessage(ai.Text("follow up"))})
	if strings.Join(prompts, "|") != "/review|follow up" {
		t.Fatal(prompts)
	}
}

func TestThinkingBeforeFirstReply(t *testing.T) {
	for _, n := range []int{1, 2} {
		m, _ := testModel(t, &ai.FakeProvider{}, "")
		for range n {
			m.Update(ctrl('t'))
		}
		m.Update(entry{role: ai.User, text: "start"})
		m.Update(preview{entry{role: ai.Assistant, thinking: "first thought"}})
		if strings.Contains(m.View().Content, "first thought") != (n == 1) {
			t.Fatalf("unexpected thinking visibility after %d toggles", n)
		}
	}
}
