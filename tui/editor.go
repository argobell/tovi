package tui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
)

const maxLines = 10000

type paste struct {
	start, end int
	text       string
}

type draft struct {
	value    string
	pastes   []paste
	literals []string
}

type editor struct {
	textarea.Model
	history       []draft
	saved         draft
	index, serial int
	pastes        []paste
	literals      []string
	lines         []string
	cursor        tea.Cursor
}

func newEditor() editor {
	a := textarea.New()
	a.ShowLineNumbers = false
	a.DynamicHeight = true
	a.MinHeight, a.MaxHeight = 1, 6
	a.MaxContentHeight = math.MaxInt
	a.MaxWidth = 0
	a.Prompt = "❯ "
	a.Placeholder = "Describe a task or paste code…"
	a.SetVirtualCursor(false)
	a.SetWidth(80)
	a.Focus()
	return editor{Model: a}
}

func (e *editor) snapshot() draft {
	return draft{e.Value(), e.pastes, e.literals}
}

func (d draft) text() string {
	if len(d.pastes) == 0 {
		return d.value
	}
	if len(d.pastes) == 1 && d.pastes[0].start == 0 && d.pastes[0].end == len(d.value) {
		return d.pastes[0].text
	}
	value := []rune(d.value)
	var b strings.Builder
	last := 0
	for _, p := range d.pastes {
		b.WriteString(string(value[last:p.start]))
		b.WriteString(p.text)
		last = p.end
	}
	b.WriteString(string(value[last:]))
	return b.String()
}

func (e *editor) clear() {
	e.load(draft{})
	e.saved = draft{}
	e.index = len(e.history)
}

func (e *editor) submit() string {
	d := e.snapshot()
	text := d.text()
	if strings.TrimSpace(text) == "" {
		return ""
	}
	e.history = append(e.history, d)
	e.clear()
	return text
}

func (e *editor) browse(step int) {
	next := e.index + step
	if next < 0 || next > len(e.history) {
		return
	}
	if e.index == len(e.history) {
		e.saved = e.snapshot()
	}
	e.index = next
	d := e.saved
	if next < len(e.history) {
		d = e.history[next]
	}
	e.load(d)
}

func (e *editor) load(d draft) {
	e.lines = nil
	e.SelectAll()
	if d.value == "" {
		e.DeleteSelection()
		e.SetHeight(1)
	} else {
		e.Model, _ = e.Model.Update(tea.PasteMsg{Content: d.value})
	}
	e.pastes = slices.Clone(d.pastes)
	e.literals = d.literals
}

func (e *editor) pasteLabel(text string) string {
	lines := strings.Count(text, "\n") + 1
	count, unit := lines, "lines"
	if lines <= 6 {
		n := utf8.RuneCountInString(text)
		if n <= 600 && !strings.ContainsAny(text, "\t\uFFFD") && text == clean(text) {
			return text
		}
		if lines == 1 {
			count, unit = n, "chars"
		}
	}
	e.serial++
	return fmt.Sprintf("[paste #%d +%d %s]", e.serial, count, unit)
}

func slashCommand(text string) string {
	if strings.HasPrefix(text, "/") {
		for word := range strings.FieldsSeq(text) {
			return word
		}
	}
	return ""
}

func (e *editor) restore(parts []string) {
	if len(parts) == 0 {
		return
	}
	current := e.saved
	if e.index == len(e.history) {
		current = e.snapshot()
	}
	var restored draft
	labels := make([]string, 0, len(parts)+1)
	pos := 0
	for _, text := range parts {
		if cmd := slashCommand(text); cmd != "" {
			restored.literals = append(restored.literals, cmd)
		}
		label := e.pasteLabel(text)
		labels = append(labels, label)
		end := pos + utf8.RuneCountInString(label)
		if label != text {
			restored.pastes = append(restored.pastes, paste{pos, end, text})
		}
		pos = end + 2
	}
	if current.value != "" {
		labels = append(labels, current.value)
		restored.literals = append(restored.literals, current.literals...)
		for _, p := range current.pastes {
			restored.pastes = append(restored.pastes, paste{p.start + pos, p.end + pos, p.text})
		}
	}
	restored.value = strings.Join(labels, "\n\n")
	if strings.Count(restored.value, "\n") >= maxLines {
		text := restored.text()
		restored.value = e.pasteLabel(text)
		restored.pastes = []paste{{0, len(restored.value), text}}
	}
	e.saved = draft{}
	e.index = len(e.history)
	e.load(restored)
}

func (e *editor) render() ([]string, *tea.Cursor) {
	if e.lines == nil {
		e.lines = strings.Split(e.View(), "\n")
		e.cursor = *e.Cursor()
	}
	return e.lines, new(e.cursor)
}

func (e *editor) update(msg tea.Msg) string {
	e.lines = nil
	if len(e.literals) > 0 && e.Length() == 0 {
		e.literals = nil
	}
	var folded string
	var extra int
	switch k := msg.(type) {
	case tea.KeyPressMsg:
		key := k.String()
		switch key {
		case "up":
			if e.Line() == 0 && e.LineInfo().RowOffset == 0 {
				e.browse(-1)
				return ""
			}
		case "down":
			info := e.LineInfo()
			if e.Line() == e.LineCount()-1 && info.RowOffset == info.Height-1 {
				e.browse(1)
				return ""
			}
		case "shift+enter", "ctrl+j", "enter", "ctrl+m":
			extra = 1
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "delete", "ctrl+d", "backspace", "shift+backspace", "ctrl+h":
			if e.HasSelection() {
				break
			}
			forward := key == "delete" || key == "ctrl+d"
			if len(e.pastes) > 0 && e.deletePaste(forward) {
				return ""
			}
			if forward {
				e.Model, _ = e.Model.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
			}
		case "ctrl+u":
			if !e.HasSelection() && e.Column() == 0 {
				return ""
			}
		case "alt+c", "alt+l", "alt+u":
			if len(e.pastes) > 0 {
				return ""
			}
		}
	case tea.PasteMsg:
		label := e.pasteLabel(k.Content)
		if label != k.Content {
			folded = k.Content
			msg = tea.PasteMsg{Content: label}
		}
		extra = strings.Count(label, "\n")
	}
	if a, b, ok := e.Selection(); ok {
		extra -= b.Row - a.Row
	}
	if e.LineCount()+extra > maxLines {
		return "Draft too long. Paste the block as a single message."
	}
	if len(e.pastes) == 0 && folded == "" {
		e.Model, _ = e.Model.Update(msg)
	} else {
		e.edit(msg, folded)
	}
	e.EndSelection()
	return ""
}

func (e *editor) position() int {
	if e.Line() == 0 {
		return e.Column()
	}
	value := e.Value()
	line := value
	for range e.Line() {
		_, line, _ = strings.Cut(line, "\n")
	}
	return utf8.RuneCountInString(value[:len(value)-len(line)]) + e.Column()
}

func (e *editor) snap(before, pos int) {
	for _, p := range e.pastes {
		if pos <= p.start || pos >= p.end {
			continue
		}
		target, direction := p.start+1, tea.KeyLeft
		if pos > before {
			target, direction = p.end-1, tea.KeyRight
		}
		k := tea.KeyPressMsg{Code: direction}
		if e.HasSelection() {
			k.Mod = tea.ModShift
		}
		e.SetCursorColumn(e.Column() + target - pos)
		e.Model, _ = e.Model.Update(k)
		return
	}
}

func (e *editor) edit(msg tea.Msg, folded string) {
	old := e.Length()
	before := e.position()
	selected := utf8.RuneCountInString(e.SelectedText())
	e.Model, _ = e.Model.Update(msg)
	pos := e.position()
	delta := e.Length() - old
	if delta == 0 {
		k, isKey := msg.(tea.KeyPressMsg)
		if selected == 0 || (isKey && k.Text == "" && k.Code != tea.KeyEnter) {
			e.snap(before, pos)
			return
		}
	}
	end := pos - delta
	start := min(before, pos, end)
	if selected > 0 {
		start = end - selected
	}
	e.replace(start, end, pos, folded)
	e.snap(before, e.position())
}

func (e *editor) deletePaste(forward bool) bool {
	pos := e.position()
	for _, p := range e.pastes {
		if forward && pos == p.start || !forward && pos == p.end {
			e.remove(p.start, p.end, pos)
			e.replace(p.start, p.end, p.start, "")
			e.snap(0, e.position())
			return true
		}
	}
	return false
}

func (e *editor) remove(start, end, pos int) {
	value := []rune(e.Value())
	row := e.Cursor().Y + e.ScrollYOffset() - e.LineInfo().RowOffset
	col := e.Column() + start - pos
	e.SetValue(string(slices.Delete(value, start, end)))
	e.BeginSelection(0, row-e.ScrollYOffset())
	e.EndSelection()
	e.SetCursorColumn(col)
	e.Model, _ = e.Model.Update(nil)
}

func (e *editor) replace(start, end, pos int, folded string) {
	delta := pos - end
	kept := e.pastes[:0]
	for _, p := range e.pastes {
		switch {
		case p.end <= start:
		case p.start >= end:
			p.start += delta
			p.end += delta
		default:
			left, right := max(0, start-p.start), max(0, p.end-end)
			if left+right > 0 {
				e.remove(pos-left, pos+right, pos)
				delta -= left + right
			}
			continue
		}
		kept = append(kept, p)
	}
	e.pastes = kept
	if folded != "" {
		i, _ := slices.BinarySearchFunc(e.pastes, start, func(p paste, n int) int { return p.start - n })
		e.pastes = slices.Insert(e.pastes, i, paste{start, pos, folded})
	}
}
