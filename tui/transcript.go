package tui

import (
	"cmp"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/argobell/tovi/ai"
)

func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, ansi.Strip(text))
}

type entry struct {
	role           ai.Role
	text, thinking string
	expanded       bool
	elapsed        time.Duration
	usage          *ai.Usage
	stop           ai.StopReason
}

func thought(block ai.AssistantContent) (ai.ThinkingContent, bool) {
	if p, ok := block.(*ai.ThinkingContent); ok && p != nil {
		return *p, true
	}
	t, ok := block.(ai.ThinkingContent)
	return t, ok
}

func messageEntry(msg ai.Message) entry {
	switch v := msg.(type) {
	case *ai.AssistantMessage:
		return messageEntry(*v)
	case *ai.ToolResultMessage:
		return messageEntry(*v)
	case ai.ToolResultMessage:
		return entry{role: ai.ToolResult, text: v.ToolName}
	case ai.AssistantMessage:
		e := entry{role: ai.Assistant, text: v.Text(), stop: v.StopReason}
		if v.Usage != nil {
			e.usage = new(*v.Usage)
		}
		var b strings.Builder
		for _, block := range v.Content {
			if t, ok := thought(block); ok && !t.Redacted {
				b.WriteString(t.Thinking)
			}
		}
		e.thinking = b.String()
		return e
	default:
		return entry{role: msg.Role(), text: msg.Text()}
	}
}

const (
	spacer = iota
	thinkingHeader
	thinkingBody
	messageBody
)

type position struct{ item, part, line, cell int }

type tail struct {
	row, offset, line int
	fence             string
}

type transcript struct {
	tail      tail
	entries   []entry
	live      entry
	base      int
	rows      []string
	positions []position
	anchor    *position
	view      viewport.Model
	expandAll bool
	usage     *ai.Usage
}

func (m *model) add(e entry) {
	t := &m.transcript
	if e.usage != nil {
		if t.usage == nil {
			t.usage = &ai.Usage{}
		}
		t.usage.Input += e.usage.Input
		t.usage.Output += e.usage.Output
	}
	m.show(e)
	if t.live.text != "" || t.live.thinking != "" {
		t.entries = append(t.entries, t.live)
	}
	t.live = entry{expanded: t.expandAll}
	t.tail = tail{}
	t.base = len(t.rows)
}

func (m *model) show(e entry) {
	t := &m.transcript
	e.thinking = clean(e.thinking)
	e.expanded = t.live.expanded
	start := t.tail
	if start.offset > 0 && e.role == ai.Assistant &&
		e.thinking == t.live.thinking && e.elapsed == t.live.elapsed &&
		strings.HasPrefix(e.text, t.live.text[:start.offset]) {
		rest := e.text[start.offset:]
		if cleaned := clean(rest); cleaned != rest {
			e.text = e.text[:start.offset] + cleaned
		}
		t.rows = t.rows[:start.row]
		t.positions = t.positions[:start.row]
		m.renderBody(len(t.entries), e, "  ", start)
	} else {
		e.text = clean(e.text)
		t.rows = t.rows[:t.base]
		t.positions = t.positions[:t.base]
		t.tail = tail{}
		if m.width > 0 {
			m.renderEntry(len(t.entries), e)
		}
	}
	t.live = e
}

func (t *transcript) plain() string {
	var b strings.Builder
	for _, e := range t.entries {
		if e.text == "" {
			continue
		}
		switch e.role {
		case ai.User:
			b.WriteString("> ")
		case ai.Assistant:
		case ai.ToolResult:
			b.WriteString("  Tool: ")
		default:
			continue
		}
		b.WriteString(strings.TrimRight(e.text, "\n"))
		b.WriteByte('\n')
	}
	return b.String()
}

func (m *model) reflow() {
	if m.width == 0 {
		return
	}
	t := &m.transcript
	t.view = viewport.New(viewport.WithWidth(m.width - 2*m.padding()))
	clear(t.rows)
	t.rows = append(t.rows[:0], m.styles.header(m.width-2*m.padding(), m.opts.Version)...)
	t.positions = t.positions[:0]
	for i := range t.rows {
		t.positions = append(t.positions, position{item: -1, line: i})
	}
	for i, e := range t.entries {
		m.renderEntry(i, e)
	}
	t.base = len(t.rows)
	t.tail = tail{}
	m.renderEntry(len(t.entries), t.live)
}

func (m *model) renderEntry(index int, e entry) {
	if e.text == "" && e.thinking == "" {
		return
	}
	s, t := &m.styles, &m.transcript
	t.appendLine(index, spacer, 0, "")
	if e.thinking != "" {
		icon := "▸ "
		if e.expanded {
			icon = "▾ "
		}
		if s.ascii {
			icon = "> "
			if e.expanded {
				icon = "v "
			}
		}
		label := "Thinking"
		if e.elapsed > 0 {
			label = fmt.Sprintf("Thought for %.1fs", e.elapsed.Seconds())
		}
		t.appendLine(index, thinkingHeader, 0, s.muted.Render(icon+label))
		if e.expanded {
			for i, line := range strings.Split(e.thinking, "\n") {
				t.appendLine(index, thinkingBody, i, s.muted.Render("  "+line))
			}
		}
	}
	if e.text == "" {
		return
	}
	var prefix string
	switch e.role {
	case ai.User:
		prefix = s.prompt.Render(s.arrow + " ")
	case ai.Assistant:
		prefix = s.prompt.Render(s.star + " ")
	case ai.ToolResult:
		prefix = s.tool.Render("  Tool  ")
	default:
		prefix = s.failure.Render("! ")
	}
	m.renderBody(index, e, prefix, tail{})
}

func (m *model) renderBody(index int, e entry, prefix string, start tail) {
	t := &m.transcript
	for rest := e.text[start.offset:]; rest != ""; {
		raw, next, complete := strings.Cut(rest, "\n")
		line := strings.ReplaceAll(raw, "\t", "    ")
		if e.role == ai.Assistant {
			line = m.styles.markdown(line, &start.fence)
		}
		t.appendLine(index, messageBody, start.line, prefix+line)
		if !complete {
			break
		}
		start.line++
		start.offset += len(raw) + 1
		start.row = len(t.rows)
		if index == len(t.entries) && e.role == ai.Assistant {
			t.tail = start
		}
		prefix, rest = "  ", next
	}
}

func (t *transcript) appendLine(index, part, line int, text string) {
	w := t.view.Width()
	p := position{item: index, part: part, line: line}
	if len(text) <= w || ansi.StringWidth(text) <= w {
		t.rows = append(t.rows, text)
		t.positions = append(t.positions, p)
		return
	}
	text = ansi.Hardwrap(text, w, true)
	if strings.Contains(text, "\x1b") {
		var b strings.Builder
		wr := lipgloss.NewWrapWriter(&b)
		wr.Write([]byte(text))
		wr.Close()
		text = b.String()
	}
	for row := range strings.SplitSeq(text, "\n") {
		t.rows = append(t.rows, row)
		t.positions = append(t.positions, p)
		p.cell += ansi.StringWidth(row)
	}
}

func (t *transcript) top(height int) int {
	bottom := max(0, len(t.rows)-height)
	if t.anchor == nil {
		return bottom
	}
	a := *t.anchor
	i := sort.Search(len(t.positions), func(i int) bool {
		p := t.positions[i]
		return cmp.Or(p.item-a.item, p.part-a.part, p.line-a.line, p.cell-a.cell) > 0
	})
	return min(bottom, max(0, i-1))
}

func (m *model) followBottom() {
	t := &m.transcript
	if t.anchor == nil {
		return
	}
	h, _, _, _ := m.layout()
	if h > 0 && t.top(h)+h >= len(t.rows) {
		t.anchor = nil
	}
}

func (m *model) toggleThinking() {
	t := &m.transcript
	hasThinking := t.live.thinking != ""
	open := hasThinking && t.live.expanded
	for _, e := range t.entries {
		if e.thinking != "" {
			hasThinking = true
			open = open || e.expanded
		}
	}
	expand := !open
	if !hasThinking {
		expand = !t.expandAll
	}
	t.expandAll, t.live.expanded = expand, expand
	for i := range t.entries {
		t.entries[i].expanded = expand
	}
	m.reflow()
}

func (m *model) click(msg tea.MouseClickMsg) {
	h, _, _, _ := m.layout()
	x := msg.X - m.padding()
	if msg.Button != tea.MouseLeft || msg.Mod != 0 || msg.Y < 0 || msg.Y >= h || x < 0 {
		return
	}
	t := &m.transcript
	top := t.top(h)
	row := top + msg.Y
	if row >= len(t.rows) || t.positions[row].part != thinkingHeader || x >= ansi.StringWidth(t.rows[row]) {
		return
	}
	e := &t.live
	if i := t.positions[row].item; i < len(t.entries) {
		e = &t.entries[i]
	}
	e.expanded = !e.expanded
	if e.expanded && msg.Y == h-1 {
		t.anchor = new(t.positions[row])
	} else if t.anchor == nil {
		t.anchor = new(t.positions[top])
	}
	m.reflow()
}

func (m *model) scroll(msg tea.Msg) {
	t := &m.transcript
	h, _, _, _ := m.layout()
	if h <= 0 {
		return
	}
	top := t.top(h)
	margin := max(h, t.view.MouseWheelDelta)
	start := max(0, top-margin)
	end := min(len(t.rows), top+h+margin)
	t.view.SetHeight(h)
	t.view.SetContentLines(t.rows[start:end])
	t.view.SetYOffset(top - start)
	t.view, _ = t.view.Update(msg)
	y := start + t.view.YOffset()
	t.anchor = new(t.positions[y])
}

var inline = regexp.MustCompile("`[^`]+`|\\*\\*[^*]+\\*\\*")

func (s *styles) markdown(line string, fence *string) string {
	trim := strings.TrimLeft(line, " ")
	if *fence != "" {
		if strings.HasPrefix(trim, *fence) && strings.Trim(strings.TrimSpace(trim), (*fence)[:1]) == "" {
			*fence = ""
			return ""
		}
		return s.code.Render(line)
	}
	if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
		info := strings.TrimLeft(trim, trim[:1])
		if trim[0] != '`' || !strings.Contains(info, "`") {
			*fence = trim[:len(trim)-len(info)]
			return s.tool.Render(cmp.Or(strings.TrimSpace(info), "code"))
		}
	}
	body := strings.TrimLeft(line, "#")
	if n := len(line) - len(body); n > 0 && n <= 6 && strings.HasPrefix(body, " ") {
		return s.heading.Render(s.inline(body[1:]))
	}
	if !s.ascii && (strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* ") || strings.HasPrefix(trim, "+ ")) {
		line = line[:len(line)-len(trim)] + "• " + trim[2:]
	}
	return s.inline(line)
}

func (s *styles) inline(line string) string {
	if !strings.ContainsAny(line, "*`") {
		return line
	}
	return inline.ReplaceAllStringFunc(line, func(token string) string {
		if token[0] == '*' {
			return s.bold.Render(token[2 : len(token)-2])
		}
		return s.code.Render(token[1 : len(token)-1])
	})
}
