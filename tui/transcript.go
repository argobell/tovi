package tui

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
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
	tool           *tool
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

type messages struct{ calls map[string]tool }

func (s *messages) messageEntry(msg ai.Message) entry {
	switch v := msg.(type) {
	case *ai.AssistantMessage:
		return s.messageEntry(*v)
	case *ai.ToolResultMessage:
		return s.messageEntry(*v)
	case ai.ToolResultMessage:
		return s.toolResult(v)
	case ai.AssistantMessage:
		if calls := v.ToolCalls(); len(calls) > 0 {
			s.calls = make(map[string]tool, len(calls))
			for _, call := range calls {
				s.calls[call.ID] = newTool(call)
			}
		}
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
	toolHeader
	toolArg
	toolLog
	toolBody
)

type position struct{ item, part, line, cell int }

type tail struct {
	row, offset, line int
	fence             string
	thinking          bool
}

type transcript struct {
	tail           tail
	entries        []entry
	live           entry
	base           int
	rows           []string
	positions      []position
	anchor         *position
	view           viewport.Model
	expandThinking bool
	expandTools    bool
	usage          *ai.Usage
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
	if t.live.text != "" || t.live.thinking != "" || t.live.tool != nil {
		t.entries = append(t.entries, t.live)
	}
	t.live = entry{expanded: t.expandThinking}
	t.tail = tail{}
	t.base = len(t.rows)
}

func (m *model) show(e entry) {
	t := &m.transcript
	e.expanded = t.live.expanded
	if e.tool != nil && (t.live.tool == nil || t.live.tool.id != e.tool.id) {
		e.expanded = t.expandTools
	}
	start := t.tail
	text, old := &e.text, t.live.text
	if start.thinking {
		text, old = &e.thinking, t.live.thinking
	}
	if e.role == ai.Assistant && start.offset > 0 && e.elapsed == t.live.elapsed &&
		(start.thinking || e.thinking == t.live.thinking) && strings.HasPrefix(*text, old[:start.offset]) {
		rest := (*text)[start.offset:]
		if cleaned := clean(rest); cleaned != rest {
			*text = old[:start.offset] + cleaned
		}
		if start.thinking {
			e.text = clean(e.text)
		}
		t.live = e
		t.rows, t.positions = t.rows[:start.row], t.positions[:start.row]
		m.renderBody(len(t.entries), e, start)
		return
	}
	e.thinking = clean(e.thinking)
	e.text = clean(e.text)
	t.live = e
	m.refreshLive()
}

func (t *transcript) plain() string {
	var b strings.Builder
	for _, e := range t.entries {
		if e.tool != nil {
			e.writeTool(&b)
			continue
		}
		if e.text == "" || (e.role != ai.User && e.role != ai.Assistant) {
			continue
		}
		if e.role == ai.User {
			b.WriteString("> ")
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
	m.refreshLive()
}

func (m *model) renderEntry(index int, e entry) {
	if e.tool != nil {
		m.renderTool(index, e)
		return
	}
	if e.text == "" && e.thinking == "" {
		return
	}
	s, t := &m.styles, &m.transcript
	t.appendLine(index, spacer, 0, "")
	if e.thinking != "" {
		icon := s.arrowFor(e.expanded) + " "
		label := "Thinking"
		if e.elapsed > 0 {
			label = fmt.Sprintf("Thought for %.1fs", e.elapsed.Seconds())
		}
		t.appendLine(index, thinkingHeader, 0, s.muted.Render(icon+label))
	}
	m.renderBody(index, e, tail{thinking: e.expanded && e.thinking != ""})
}

func (m *model) renderBody(index int, e entry, start tail) {
	s := &m.styles
	if start.thinking {
		m.renderLines(index, e, "  ", start)
		start = tail{}
	}
	if e.text == "" {
		return
	}
	prefix := "  "
	if start.offset == 0 {
		switch e.role {
		case ai.User:
			prefix = s.prompt.Render(s.arrow + " ")
		case ai.Assistant:
			prefix = s.prompt.Render(s.star + " ")
		default:
			prefix = s.failure.Render("! ")
		}
	}
	m.renderLines(index, e, prefix, start)
}

func (m *model) renderLines(index int, e entry, prefix string, start tail) {
	t := &m.transcript
	text, part := e.text, messageBody
	if start.thinking {
		text, part = e.thinking, thinkingBody
	}
	for rest := text[start.offset:]; rest != ""; {
		raw, next, complete := strings.Cut(rest, "\n")
		line := strings.ReplaceAll(raw, "\t", "    ")
		if start.thinking {
			line = m.styles.muted.Render(line)
		} else if e.role == ai.Assistant {
			line = m.styles.markdown(line, &start.fence)
		}
		t.appendLine(index, part, start.line, prefix+line)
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

func (m *model) refresh(changed ...int) {
	t := &m.transcript
	if len(changed) == 0 || m.width == 0 {
		return
	}
	rows, positions := t.rows, t.positions
	boundary := func(item int) int { return sort.Search(t.base, func(i int) bool { return positions[i].item >= item }) }
	start := boundary(changed[0])
	end := start
	t.rows, t.positions = nil, nil
	for _, index := range changed {
		next := boundary(index)
		t.rows = append(t.rows, rows[end:next]...)
		t.positions = append(t.positions, positions[end:next]...)
		m.renderEntry(index, t.entries[index])
		end = boundary(index + 1)
	}
	t.rows = slices.Replace(rows, start, end, t.rows...)
	t.positions = slices.Replace(positions, start, end, t.positions...)
	diff := len(t.rows) - len(rows)
	t.base += diff
	t.tail.row += diff
}

func (e entry) header() int {
	if e.tool != nil {
		return toolHeader
	}
	if e.thinking != "" {
		return thinkingHeader
	}
	return spacer
}

func (m *model) toggle(part int) {
	t := &m.transcript
	mode := &t.expandThinking
	if part == toolHeader {
		mode = &t.expandTools
	}
	var indexes []int
	open := false
	for i, e := range t.entries {
		if e.header() == part {
			indexes = append(indexes, i)
			open = open || e.expanded
		}
	}
	live := t.live.header() == part
	if live {
		open = open || t.live.expanded
	} else if len(indexes) == 0 {
		open = *mode
	}
	*mode = !open
	changed := indexes[:0]
	for _, i := range indexes {
		if t.entries[i].expanded != *mode {
			t.entries[i].expanded = *mode
			changed = append(changed, i)
		}
	}
	m.refresh(changed...)
	if live || part == thinkingHeader && t.live.tool == nil {
		t.live.expanded = *mode
		if live {
			m.refreshLive()
		}
	}
}

func (m *model) refreshLive() {
	t := &m.transcript
	t.rows, t.positions = t.rows[:t.base], t.positions[:t.base]
	t.tail = tail{}
	if m.width > 0 {
		m.renderEntry(len(t.entries), t.live)
	}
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
	if row >= len(t.rows) || x >= ansi.StringWidth(t.rows[row]) {
		return
	}
	if part := t.positions[row].part; part != thinkingHeader && part != toolHeader {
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
	if e == &t.live {
		m.refreshLive()
	} else {
		m.refresh(t.positions[row].item)
	}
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
