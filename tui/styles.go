package tui

import (
	"cmp"
	"os"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type styles struct {
	code, heading, bold, success                           lipgloss.Style
	mark, leaf, prompt, muted, rule, tool, failure, branch lipgloss.Style
	ascii                                                  bool
	arrow, star, line, git, usage                          string
}

func (m *model) setStyles(dark bool) {
	mono := os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb"
	color := func(night, day string) lipgloss.Style {
		s := lipgloss.NewStyle()
		if mono {
			return s
		}
		if dark {
			return s.Foreground(lipgloss.Color(night))
		}
		return s.Foreground(lipgloss.Color(day))
	}
	s := styles{
		success: color("#9ED8AA", "#23763C"),
		code:    color("#FFC389", "#92460C"),
		mark:    color("#FF9A47", "#B85000"), leaf: color("#95C86D", "#467622"),
		prompt: color("#FFAD75", "#A24300"), muted: color("#A1A4B3", "#606373"),
		rule: color("#80583F", "#BE9479"), tool: color("#9EBFF7", "#265AA6"),
		failure: color("#F39BA4", "#B12D40"), branch: color("#C1AFF9", "#6743AB"),
		arrow: "❯", star: "✳", line: "─", git: "⎇", usage: "↑— ↓—",
	}
	if !mono {
		s.bold = lipgloss.NewStyle().Bold(true)
		s.heading = s.prompt.Bold(true)
	}
	locale := cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_CTYPE"), os.Getenv("LANG"))
	if os.Getenv("TERM") == "dumb" || locale == "C" || locale == "POSIX" {
		s.ascii = true
		s.arrow, s.star, s.line, s.git, s.usage = ">", "*", "-", "@", "in - out -"
		m.editor.Placeholder = "Describe a task or paste code..."
	}
	m.styles = s
	m.reflow()
	m.editor.lines = nil
	m.editor.SetStyles(textarea.Styles{
		Focused: textarea.StyleState{Prompt: s.prompt, Placeholder: s.muted, Selection: lipgloss.NewStyle().Reverse(true)},
		Cursor:  textarea.CursorStyle{Shape: tea.CursorBar, Blink: true},
	})
}

func (s styles) header(width int, version string) []string {
	const tagline = "From intent to code."
	version = "v" + version
	if s.ascii || width < 23 {
		return []string{s.mark.Render("tovi") + "  " + version, s.muted.Render(tagline)}
	}
	rows := []string{
		s.mark.Render(" ▄▄                  ") + s.leaf.Render("██"),
		s.mark.Render("▄██▄▄  ▄▄▄▄  ▄▄   ▄▄ ▄▄"),
		s.mark.Render(" ██   ██  ██ ▀█▄ ▄█▀ ██"),
		s.mark.Render(" ▀█▄▄ ▀█▄▄█▀  ▀█▄█▀  ██"),
	}
	if width >= 27+max(len(tagline), len(version)) {
		rows[1] += "    " + version
		rows[2] += "    " + s.muted.Render(tagline)
		return rows
	}
	return append(rows, version, s.muted.Render(tagline))
}

func (s *styles) arrowFor(expanded bool) string {
	if s.ascii {
		if expanded {
			return "v"
		}
		return ">"
	}
	if expanded {
		return "▾"
	}
	return "▸"
}

func singleLine(text string) string {
	return strings.Join(strings.Fields(clean(text)), " ")
}

func tokens(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	scale, suffix := 1000.0, "k"
	if n >= 999950 {
		scale, suffix = 1e6, "m"
	}
	return strings.TrimSuffix(strconv.FormatFloat(float64(n)/scale, 'f', 1, 64), ".0") + suffix
}

func (m *model) status(width int) string {
	s := m.styles
	usage := s.usage
	if u := m.transcript.usage; u != nil {
		usage = "↑" + tokens(u.Input) + " ↓" + tokens(u.Output)
		if s.ascii {
			usage = "in " + tokens(u.Input) + " out " + tokens(u.Output)
		}
	}
	right := s.muted.Render(usage) + "  " + s.tool.Render(singleLine(m.opts.Model))
	space := width - ansi.StringWidth(right)
	if space < 2 {
		return right
	}
	path := singleLine(m.cwd)
	branch := ""
	if m.branch != "" {
		branch = s.branch.Render("  " + s.git + " " + singleLine(m.branch))
		if ansi.StringWidth(branch)+6 > space {
			branch = ""
		}
	}
	budget := space - ansi.StringWidth(branch) - 2
	if n := ansi.StringWidth(path); n > budget {
		path = ansi.Cut(path, n-budget, n)
	}
	left := s.muted.Render(path) + branch
	return left + strings.Repeat(" ", space-ansi.StringWidth(left)) + right
}
