package tui

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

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

type transcript struct {
	entries   []entry
	live      entry
	base      int
	rows      []string
	width     int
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
	t.base = len(t.rows)
}

func (m *model) show(e entry) {
	t := &m.transcript
	e.thinking = clean(e.thinking)
	e.expanded = t.live.expanded
	e.text = clean(e.text)
	t.rows = t.rows[:t.base]
	if m.width > 0 {
		m.renderEntry(e)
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
	t.width = m.width - 2*m.padding()
	clear(t.rows)
	t.rows = append(t.rows[:0], m.styles.header(m.width-2*m.padding(), m.opts.Version)...)
	for _, e := range t.entries {
		m.renderEntry(e)
	}
	t.base = len(t.rows)
	m.renderEntry(t.live)
}

func (m *model) renderEntry(e entry) {
	if e.text == "" && e.thinking == "" {
		return
	}
	s, t := &m.styles, &m.transcript
	t.appendLine("")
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
		t.appendLine(s.muted.Render(icon + label))
		if e.expanded {
			for _, line := range strings.Split(e.thinking, "\n") {
				t.appendLine(s.muted.Render("  " + line))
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
	code := false
	for _, line := range strings.Split(strings.TrimSuffix(e.text, "\n"), "\n") {
		line = strings.ReplaceAll(line, "\t", "    ")
		if e.role == ai.Assistant {
			line = s.markdown(line, &code)
		}
		t.appendLine(prefix + line)
		prefix = "  "
	}
}

func (t *transcript) appendLine(text string) {
	w := t.width
	if len(text) <= w || ansi.StringWidth(text) <= w {
		t.rows = append(t.rows, text)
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
	t.rows = append(t.rows, strings.Split(text, "\n")...)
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

var inline = regexp.MustCompile("`[^`]+`|\\*\\*[^*]+\\*\\*")

func (s *styles) markdown(line string, code *bool) string {
	trim := strings.TrimLeft(line, " ")
	if strings.HasPrefix(trim, "```") && !strings.Contains(trim[3:], "`") && (!*code || strings.TrimSpace(trim) == "```") {
		*code = !*code
		if *code {
			return s.tool.Render(cmp.Or(strings.TrimSpace(trim[3:]), "code"))
		}
		return ""
	}
	if *code {
		return s.code.Render(line)
	}
	body := strings.TrimLeft(line, "#")
	if n := len(line) - len(body); n > 0 && n <= 6 && strings.HasPrefix(body, " ") {
		return s.heading.Render(body[1:])
	}
	if !s.ascii && (strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* ") || strings.HasPrefix(trim, "+ ")) {
		line = line[:len(line)-len(trim)] + "• " + trim[2:]
	}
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
