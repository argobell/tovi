package tui

import (
	"cmp"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type styles struct {
	code, heading, bold                                    lipgloss.Style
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
		code: color("#FFC389", "#92460C"),
		mark: color("#FF9A47", "#B85000"), leaf: color("#95C86D", "#467622"),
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
	m.editor.SetStyles(textarea.Styles{
		Focused: textarea.StyleState{Prompt: s.prompt, Placeholder: s.muted, Selection: lipgloss.NewStyle().Reverse(true)},
		Cursor:  textarea.CursorStyle{Shape: tea.CursorBar, Blink: true},
	})
	m.editor.SetPromptFunc(2, func(info textarea.PromptInfo) string {
		if info.LineNumber == 0 {
			return s.arrow + " "
		}
		return "  "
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

func (m *model) resize(w, h int) {
	m.width, m.height = max(1, w), max(1, h)
	m.reflow()
	m.editor.MaxHeight = min(6, max(1, h-4))
	m.editor.SetWidth(m.width - 2*m.padding())
	m.editor.Model, _ = m.editor.Model.Update(nil)
}

func (m *model) padding() int {
	if m.width >= 60 {
		return 2
	}
	return 0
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

func (m *model) layout() (height, footer int, rules, running bool) {
	height = m.height - m.editor.Height()
	footer = min(2, height)
	height -= footer
	rules = height >= 2
	if rules {
		height -= 2
	}
	running = m.cancel != nil && height > 0
	if running {
		height--
	}
	return
}

func (m *model) View() tea.View {
	v := tea.View{AltScreen: true, MouseMode: tea.MouseModeCellMotion}
	if m.width == 0 {
		return v
	}
	s := m.styles
	pad := m.padding()
	w := m.width - 2*pad
	h, footer, rules, running := m.layout()
	var rule string
	if rules {
		rule = s.rule.Render(strings.Repeat(s.line, w))
	}
	lines := make([]string, h, m.height)
	rows := m.transcript.rows
	copy(lines, rows[m.transcript.top(h):])
	if running {
		activity := fmt.Sprintf("%s %s  %ds", s.prompt.Render(m.spinner.View()), cmp.Or(singleLine(m.tool), "Working"), int(time.Since(m.started).Seconds()))
		lines = append(lines, activity)
	}
	if rule != "" {
		lines = append(lines, rule)
	}
	offset := len(lines)
	lines = append(lines, strings.Split(m.editor.View(), "\n")...)
	if rule != "" {
		lines = append(lines, rule)
	}
	if footer > 0 {
		lines = append(lines, m.status(w))
	}
	if footer == 2 {
		hint := "enter send"
		if m.cancel != nil {
			hint = "esc interrupt"
		} else if len(hint+"    shift+enter newline") <= w {
			hint += "    shift+enter newline"
		}
		if m.transcript.anchor != nil {
			hint = "ctrl+end latest"
		} else if len(hint+"    ctrl+t thinking") <= w {
			hint += "    ctrl+t thinking"
		}
		if len(hint+"    ctrl+c clear") <= w {
			hint += "    ctrl+c clear"
		}
		lines = append(lines, s.muted.Render(cmp.Or(m.notice, hint)))
	}
	margin := strings.Repeat(" ", pad)
	for i, line := range lines {
		lines[i] = margin + ansi.Truncate(line, w, "")
	}
	v.Content = strings.Join(lines, "\n")
	v.Cursor = m.editor.Cursor()
	v.Cursor.X = min(m.width-1, v.Cursor.X+pad)
	v.Cursor.Y = min(m.height-1, v.Cursor.Y+offset)
	return v
}
