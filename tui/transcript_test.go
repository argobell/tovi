package tui

import (
	"context"
	"fmt"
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

func TestReadWhileStreaming(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 25})
	m.Update(tea.PasteMsg{Content: "keep me"})
	var b strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&b, "row %04d %s\n", i, strings.Repeat("中", 42))
		if i == 899 || i == 999 {
			m.Update(preview{entry{role: ai.Assistant, text: b.String()}})
		}
		if i == 899 {
			m.Update(key(tea.KeyPgUp))
		}
	}
	top := func() string { return strings.TrimSpace(strings.Split(ansi.Strip(m.View().Content), "\n")[0]) }
	first := top()
	if !strings.HasPrefix(first, "row 08") || !strings.Contains(m.View().Content, "ctrl+end") {
		t.Fatal(first, m.View().Content)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 25})
	if !strings.HasPrefix(top(), first[:8]) {
		t.Fatalf("anchor moved from %q to %q", first, top())
	}
	m.Update(entry{role: ai.Assistant, text: b.String()})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 25})
	if top() != first {
		t.Fatal(top(), first)
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if top() == first {
		t.Fatal("wheel did not scroll")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl})
	if !strings.Contains(m.View().Content, "row 0999") || m.editor.text() != "keep me" {
		t.Fatal(m.View().Content)
	}
	m.Update(entry{role: ai.Assistant, text: "new tail"})
	if !strings.Contains(m.View().Content, "new tail") {
		t.Fatal("did not resume following")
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
	submit(m, "start", key(tea.KeyEnter))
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

func TestClickThinking(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(entry{role: ai.Assistant, thinking: "first detail", text: "first reply", elapsed: time.Second})
	live := entry{role: ai.Assistant, thinking: "second detail"}
	m.Update(preview{live})
	m.Update(tea.PasteMsg{Content: "draft"})
	view := func() string { return ansi.Strip(m.View().Content) }
	click := func(label string, x int) {
		t.Helper()
		for y, line := range strings.Split(view(), "\n") {
			if strings.Contains(line, label) {
				m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
				return
			}
		}
		t.Fatalf("%q not visible in %s", label, view())
	}
	check := func(first, second bool) {
		t.Helper()
		if strings.Contains(view(), "first detail") != first || strings.Contains(view(), "second detail") != second || m.editor.text() != "draft" {
			t.Fatal(view())
		}
	}
	click("Thinking", m.padding())
	check(false, true)
	live.text = "second reply"
	m.Update(preview{live})
	m.Update(live)
	check(false, true)
	click("Thought for", m.padding()+5)
	check(true, true)
	click("first reply", m.padding())
	click("Thinking", m.width-1)
	check(true, true)
	click("Thinking", m.padding())
	check(true, false)
	m.Update(ctrl('t'))
	check(false, false)
	m.Update(ctrl('t'))
	check(true, true)
}

func TestClickLongThinking(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(entry{role: ai.User, text: strings.Repeat("history\n", 32)})
	m.Update(entry{role: ai.Assistant, thinking: strings.Repeat("detail\n", 30), text: "ok"})
	m.Update(entry{role: ai.User, text: "next"})
	m.Update(tea.WindowSizeMsg{Width: 52, Height: 17})
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	for y, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if !strings.Contains(line, "Thinking") {
			continue
		}
		click := tea.MouseClickMsg{Button: tea.MouseLeft, X: m.padding(), Y: y}
		m.Update(tea.MouseClickMsg{Button: tea.MouseRight, X: click.X, Y: y})
		m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: click.X, Y: y, Mod: tea.ModShift})
		if strings.Contains(m.View().Content, "detail") {
			t.Fatal("unexpected toggle")
		}
		m.Update(click)
		if !strings.Contains(m.View().Content, "detail") {
			t.Fatal(m.View().Content)
		}
		for i, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if strings.Contains(line, "Thinking") {
				click.Y = i
				break
			}
		}
		m.Update(click)
		if strings.Contains(m.View().Content, "detail") {
			t.Fatal(m.View().Content)
		}
		return
	}
	t.Fatal(m.View().Content)
}

func TestResumeFollowing(t *testing.T) {
	for _, action := range []string{"resize", "collapse", "click then collapse", "page down"} {
		t.Run(action, func(t *testing.T) {
			m, _ := testModel(t, &ai.FakeProvider{}, "")
			m.Update(tea.WindowSizeMsg{Width: 80, Height: 17})
			m.Update(entry{role: ai.Assistant, thinking: strings.Repeat("note\n", 30), text: "answer"})
			if action == "click then collapse" {
				for y, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
					if strings.Contains(line, "Thinking") {
						m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: m.padding(), Y: y})
						break
					}
				}
			} else {
				m.Update(ctrl('t'))
				m.Update(key(tea.KeyPgUp))
			}
			if !strings.Contains(m.View().Content, "ctrl+end") {
				t.Fatal("expected to be reading history")
			}
			switch action {
			case "resize":
				m.Update(tea.WindowSizeMsg{Width: 80, Height: 60})
			case "page down":
				m.Update(key(tea.KeyPgDown))
			default:
				m.Update(ctrl('t'))
			}
			if strings.Contains(m.View().Content, "ctrl+end") {
				t.Error("still showing jump hint at bottom")
			}
			m.Update(preview{entry{role: ai.Assistant, text: strings.Repeat("new\n", 65) + "latest reply"}})
			if !strings.Contains(m.View().Content, "latest reply") {
				t.Error("new output scrolled out of view")
			}
		})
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

func TestGrowingReply(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	reply := entry{role: ai.Assistant, thinking: "note", elapsed: time.Second}
	m.Update(ctrl('t'))
	for _, chunk := range []string{
		"## Heading\n```go\n", "\tfmt.Print", "ln(\"**raw**\")\n", "```\n", "- **item**",
		"\n\x1b]52;c;hide", "me\aOK\n", "中文 🦊",
	} {
		reply.text += chunk
		m.Update(preview{reply})
		got := m.View().Content
		m.reflow()
		if want := m.View().Content; got != want {
			t.Fatalf("incremental layout changed after reflow for %q\n%s\n%s", chunk, got, want)
		}
	}
	reply.text = "Final answer\ncorrected by provider"
	m.Update(reply)
	got := ansi.Strip(m.View().Content)
	if !strings.Contains(got, "corrected by provider") || strings.Contains(got, "Heading") {
		t.Fatal(got)
	}
}

func BenchmarkGrowingReply(b *testing.B) {
	s, err := coding.NewAgentSession(coding.Config{Model: ai.Model{ID: "demo"}, Provider: &ai.FakeProvider{}})
	if err != nil {
		b.Fatal(err)
	}
	m := newModel(b.Context(), s, Options{})
	m.resize(80, 24)
	const line = "- **Check** `go.mod` before compiling the binary.\n"
	text := strings.Repeat(line, 10100)
	size := 10000 * len(line)
	m.Update(preview{entry{role: ai.Assistant, text: text[:size]}})
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		i = (i + 1) % 100
		m.Update(preview{entry{role: ai.Assistant, text: text[:size+i*len(line)]}})
		_ = m.View()
	}
}

func TestMarkdownFenceLength(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	body := "````md\n## literal\n```\n**raw**\n````\n## **Title** with `code`"
	m.Update(entry{role: ai.Assistant, text: body})
	got := ansi.Strip(m.View().Content)
	for _, want := range []string{"## literal", "```", "**raw**", "Title with code"} {
		if !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
}

func TestToggleDuringStream(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(entry{role: ai.Assistant, thinking: "first thought", text: "first answer"})
	m.Update(entry{role: ai.ToolResult, tool: &tool{name: "read", arg: "file"}, text: "one\ntwo"})
	m.Update(entry{role: ai.Assistant, thinking: "second thought", text: "second answer"})
	m.Update(preview{entry{role: ai.Assistant, text: "start\n```go\npartial"}})
	for i, k := range "otot" {
		m.Update(ctrl(k))
		m.Update(preview{entry{role: ai.Assistant, text: "start\n```go\npartial" + strings.Repeat("x", i+1)}})
		got := m.View().Content
		m.reflow()
		if got != m.View().Content {
			t.Fatalf("toggle %c changed stream layout", k)
		}
	}
}

func TestCopyAndBranch(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(tea.PasteMsg{Content: "select"})
	m.Update(ctrl('g'))
	if _, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl | tea.ModShift}); cmd == nil {
		t.Fatal("missing copy command")
	}
	old := m.branchRequest
	m.gitBranch()
	m.Update(branchMsg{m.branchRequest, "current"})
	m.Update(branchMsg{old, "old"})
	if m.branch != "current" {
		t.Fatal(m.branch)
	}
}

func TestGrowingThinking(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(ctrl('t'))
	for _, e := range []entry{
		{role: ai.Assistant, thinking: "one\ntw"},
		{role: ai.Assistant, thinking: "one\ntwo\nthree"},
		{role: ai.Assistant, thinking: "one\ntwo\nthree", text: "\x1b[31mfirst"},
		{role: ai.Assistant, thinking: "one\ntwo\nthree", text: "first\nsecond", elapsed: time.Second},
		{role: ai.Assistant, thinking: "new", text: "corrected"},
	} {
		m.Update(preview{e})
		got := m.View().Content
		m.reflow()
		if got != m.View().Content {
			t.Fatal(got)
		}
	}
}
