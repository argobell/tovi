package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func key(code rune) tea.KeyPressMsg  { return tea.KeyPressMsg{Code: code} }
func ctrl(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code, Mod: tea.ModCtrl} }

func (e *editor) text() string { return e.snapshot().text() }

func TestEditorHistory(t *testing.T) {
	e := newEditor()
	e.update(tea.PasteMsg{Content: "你好 🦊"})
	for range 7 {
		e.update(ctrl('j'))
		e.update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	}
	want := "你好 🦊" + strings.Repeat("\nx", 7)
	if e.text() != want || e.Height() != 6 || e.Cursor().Y != 5 {
		t.Fatalf("draft %q, height %d, cursor %v", e.text(), e.Height(), e.Cursor())
	}
	e.submit()
	e.update(tea.PasteMsg{Content: "draft"})
	e.update(key(tea.KeyUp))
	if e.text() != want {
		t.Fatal(e.text())
	}
	e.update(key(tea.KeyUp))
	if e.Line() != 6 {
		t.Fatal(e.Line())
	}
	e.update(key(tea.KeyDown))
	e.update(key(tea.KeyDown))
	if e.text() != "draft" {
		t.Fatal(e.text())
	}
}

func TestPaste(t *testing.T) {
	e := newEditor()
	long := strings.Repeat("代码", 301)
	recipe := "build:\n\tgo build ."
	e.update(tea.PasteMsg{Content: long})
	label := e.Value()
	if label != "[paste #1 +602 chars]" {
		t.Fatal(label)
	}
	e.update(key(tea.KeyLeft))
	e.update(tea.PasteMsg{Content: label})
	e.update(key(tea.KeyRight))
	e.update(tea.PasteMsg{Content: recipe})
	want := label + long + recipe
	if got := e.submit(); got != want {
		t.Fatal(got)
	}
	e.update(key(tea.KeyUp))
	e.update(key(tea.KeyBackspace))
	if e.text() != label+long {
		t.Fatal(e.text())
	}
	e.update(key(tea.KeyLeft))
	e.update(key(tea.KeyDelete))
	if e.text() != label {
		t.Fatal(e.text())
	}
	e.update(key(tea.KeyDown))
	e.update(key(tea.KeyUp))
	if e.text() != want {
		t.Fatal(e.text())
	}
}

func TestPasteBoundaries(t *testing.T) {
	for _, s := range []string{strings.Repeat("中", 600), strings.Repeat("a\n", 5) + "b"} {
		e := newEditor()
		e.update(tea.PasteMsg{Content: s})
		if e.Value() != s {
			t.Fatal(e.Value())
		}
	}
}

func TestPasteSelection(t *testing.T) {
	e := newEditor()
	e.update(tea.PasteMsg{Content: "a\n你好"})
	e.update(tea.PasteMsg{Content: "\trecipe"})
	e.update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	e.update(tea.PasteMsg{Content: "替换"})
	if e.text() != "a\n你好替换" {
		t.Fatal(e.text())
	}
	e.update(tea.PasteMsg{Content: "\textra"})
	label := e.Value()
	e.update(ctrl('g'))
	e.update(tea.PasteMsg{Content: label})
	if e.text() != label {
		t.Fatal(e.text())
	}
}

func TestLineLimit(t *testing.T) {
	e := newEditor()
	e.SetValue(strings.Repeat("\n", maxLines-1))
	if e.update(ctrl('j')) == "" || e.update(tea.PasteMsg{Content: "a\nb"}) == "" || e.LineCount() != maxLines {
		t.Fatal("expected a visible limit")
	}
}

func TestSelectionAfterLineMerge(t *testing.T) {
	e := newEditor()
	e.update(tea.PasteMsg{Content: "\tgo build"})
	e.update(ctrl('j'))
	e.update(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift})
	e.update(ctrl('w'))
	e.update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModCtrl | tea.ModShift})
	e.update(tea.PasteMsg{Content: "done"})
	if e.text() != "done" {
		t.Fatal(e.text())
	}
}

func TestDeletePasteBeforeNewline(t *testing.T) {
	e := newEditor()
	e.update(tea.PasteMsg{Content: "\tfirst"})
	e.update(ctrl('j'))
	e.update(tea.PasteMsg{Content: "\tsecond"})
	e.update(ctrl('a'))
	e.update(key(tea.KeyUp))
	e.update(key(tea.KeyHome))
	e.update(key(tea.KeyDelete))
	if e.text() != "\n\tsecond" {
		t.Fatal(e.text())
	}
}

func TestDeleteEndOfLine(t *testing.T) {
	for _, last := range []string{"t", "🦊", "e\u0301"} {
		e := newEditor()
		e.update(tea.PasteMsg{Content: "tes" + last + "\nline"})
		e.update(key(tea.KeyUp))
		e.update(key(tea.KeyEnd))
		e.update(key(tea.KeyLeft))
		e.update(key(tea.KeyDelete))
		if got := e.text(); got != "tes\nline" {
			t.Errorf("deleting %q: %q", last, got)
		}
		e.update(ctrl('d'))
		if got := e.text(); got != "tesline" {
			t.Errorf("joining lines: %q", got)
		}
	}
}

func TestPasteIntegrity(t *testing.T) {
	e := newEditor()
	e.update(tea.PasteMsg{Content: "x�y"})
	if got := e.submit(); got != "x�y" {
		t.Errorf("lost literal replacement character: %q", got)
	}
	e.SetValue(strings.Repeat("\n", maxLines-1))
	e.update(ctrl('g'))
	if msg := e.update(tea.PasteMsg{Content: "one\ntwo"}); msg != "" || e.text() != "one\ntwo" {
		t.Fatal(msg)
	}
}

func TestPasteCluster(t *testing.T) {
	for _, mark := range []string{"\u0301", "\ufe0f", "\u200d"} {
		e := newEditor()
		e.SetWidth(12)
		e.update(tea.PasteMsg{Content: "abc"})
		e.update(tea.PasteMsg{Content: "\tcode"})
		e.update(tea.PasteMsg{Content: mark})
		if got := e.text(); got != "abc\tcode"+mark {
			t.Fatal(got)
		}
		e.update(key(tea.KeyLeft))
		e.update(key(tea.KeyDelete))
		if got := e.text(); got != "abc"+mark {
			t.Fatalf("mark %q: %q", mark, got)
		}
	}
}

func TestDeleteAdjacentPaste(t *testing.T) {
	e := newEditor()
	e.update(tea.PasteMsg{Content: "\tfirst"})
	e.update(tea.PasteMsg{Content: "\tsecond"})
	e.update(tea.PasteMsg{Content: "\u0301"})
	e.update(key(tea.KeyLeft))
	e.update(key(tea.KeyDelete))
	if got := e.text(); got != "\tfirst\u0301" || e.position() < e.pastes[0].end {
		t.Fatal(got, e.position())
	}
}

func TestRestoreDraft(t *testing.T) {
	e := newEditor()
	large := strings.Repeat("任务\n", 10000)
	e.update(tea.PasteMsg{Content: "\tcode"})
	e.update(tea.PasteMsg{Content: "draft!"})
	e.restore([]string{"/second", large})
	e.update(key(tea.KeyBackspace))
	want := "/second\n\n" + large + "\n\n\tcodedraft"
	if e.submit() != want {
		t.Fatal("lost original paste or draft")
	}
	e.update(key(tea.KeyUp))
	if len(e.literals) != 1 || e.literals[0] != "/second" || e.text() != want {
		t.Fatal("lost restored text in history")
	}
	e.clear()
	e.SetValue(strings.Repeat("\n", maxLines-1))
	e.restore([]string{"queued"})
	if e.text() != "queued"+strings.Repeat("\n", maxLines+1) || e.LineCount() > maxLines {
		t.Fatal("restore exceeded the line limit")
	}
}

func TestClearScrolledDraft(t *testing.T) {
	e := newEditor()
	for range 12 {
		e.update(tea.PasteMsg{Content: "line\n"})
	}
	e.clear()
	if e.Height() != 1 || e.ScrollYOffset() != 0 || e.Line() != 0 || e.HasSelection() {
		t.Fatal(e.Height(), e.ScrollYOffset(), e.Line(), e.HasSelection())
	}
	e.update(tea.PasteMsg{Content: "next"})
	if e.text() != "next" || e.Cursor().Y != 0 {
		t.Fatal(e.text(), e.Cursor())
	}
}
