package tui

import (
	"cmp"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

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
	m.refreshQueue()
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

func (m *model) refreshQueue() {
	q := m.session.QueuedMessages()
	m.pending = len(q.Steering) + len(q.FollowUp)
	clear(m.previews[:])
	marker := "↳ "
	if m.styles.ascii {
		marker = "+ "
	}
	width := m.width - 2*m.padding()
	for i := range min(m.pending, len(m.previews)) {
		group, index := q.Steering, i
		style, label := m.styles.prompt, "Steer"
		if i >= len(q.Steering) {
			group, index = q.FollowUp, i-len(q.Steering)
			style, label = m.styles.branch, "Follow-up"
		}
		prefix := style.Render(marker + label + "  ")
		text := strings.TrimSpace(group[index].Text())
		if limit := width * utf8.UTFMax; len(text) > limit {
			text = strings.ToValidUTF8(text[:limit], "") + "..."
		}
		m.previews[i] = prefix + ansi.Truncate(singleLine(text), max(0, width-ansi.StringWidth(prefix)), "...")
	}
}

func (m *model) appendQueue(lines []string, n int) []string {
	if n == 0 || n == m.pending {
		return append(lines, m.previews[:n]...)
	}
	lines = append(lines, m.previews[:n-1]...)
	return append(lines, m.styles.muted.Render("  +"+strconv.Itoa(m.pending-n+1)+" more"))
}

func (m *model) hint(width int) string {
	if m.stopping {
		return "interrupting..."
	}
	hint := "enter send"
	add := func(key string) {
		if len(hint)+len(key)+4 <= width {
			hint += "    " + key
		}
	}
	if m.cancel != nil {
		hint = "esc interrupt"
		add("enter steer")
		add("alt+enter follow-up")
	} else if m.pending > 0 && m.editor.Length() == 0 {
		if len(m.transcript.entries) > 0 {
			hint = "enter continue"
		}
		add("alt+up restore")
		add("ctrl+u clear queue")
	} else if m.transcript.anchor == nil {
		add("shift+enter newline")
		add("ctrl+c clear")
	}
	if m.transcript.anchor != nil {
		add("ctrl+end latest")
	}
	add("ctrl+/ keys")
	return hint
}

func (m *model) helpRows() []string {
	keys := []string{
		"Enter          Send or steer while running",
		"Alt+Enter      Queue a follow-up",
		"Esc            Interrupt and keep waiting messages",
		"Empty Enter    Continue pending work",
		"Alt+Up         Restore queue before draft",
		"Ctrl+U         Delete to line start or clear queue if empty",
		"Shift+Enter    New line (also Ctrl+J)",
		"Up / Down      Edit or browse input history",
		"PgUp / PgDn    Scroll (also mouse wheel)",
		"Ctrl+End       Follow latest output",
		"Ctrl+T         Toggle thinking",
		"Ctrl+O         Toggle tool details",
		"Ctrl+C         Clear draft, press twice to exit",
		"Ctrl+D         Exit when idle and empty",
		"Ctrl+/         Toggle this help",
	}
	if m.windowsKeys {
		keys = append(keys, "Ctrl+Q / Alt+Q Follow up / restore on Windows and WSL")
	}
	for _, key := range keys {
		if len(key) > m.width {
			return strings.Split(ansi.Hardwrap(strings.Join(keys, "\n"), m.width, true), "\n")
		}
	}
	return keys
}

func (m *model) scrollHelp(delta int) {
	m.helpOffset = max(0, min(m.helpOffset+delta, len(m.helpRows())-m.height+2))
}

func (m *model) helpView() string {
	lines := make([]string, m.height)
	lines[0] = m.styles.heading.Render(ansi.Truncate("Keyboard shortcuts", m.width, ""))
	if m.height > 1 {
		rows := m.helpRows()
		n := m.height - 2
		start := min(m.helpOffset, max(0, len(rows)-n))
		copy(lines[1:m.height-1], rows[start:])
		hint := "esc close"
		if len(rows) > n {
			hint += "    up/down scroll"
		}
		lines[m.height-1] = m.styles.muted.Render(ansi.Truncate(hint, m.width, ""))
	}
	return strings.Join(lines, "\n")
}
