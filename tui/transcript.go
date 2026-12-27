package tui

import (
	"strings"
	"unicode"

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
	role ai.Role
	text string
}

type transcript struct {
	entries []entry
	rows    []string
}

func (m *model) add(e entry) {
	e.text = clean(e.text)
	m.transcript.entries = append(m.transcript.entries, e)
	if m.width > 0 {
		m.renderEntry(e)
	}
}

func (t *transcript) plain() string {
	var b strings.Builder
	for _, e := range t.entries {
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
	m.transcript.rows = m.styles.header(m.width-2*m.padding(), m.opts.Version)
	for _, e := range m.transcript.entries {
		m.renderEntry(e)
	}
}

func (m *model) renderEntry(e entry) {
	s := m.styles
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
	text := strings.ReplaceAll(e.text, "\t", "    ")
	rows := ansi.Hardwrap(prefix+text, m.width-2*m.padding(), true)
	m.transcript.rows = append(m.transcript.rows, "")
	m.transcript.rows = append(m.transcript.rows, strings.Split(rows, "\n")...)
}
