package resources

import (
	"slices"
	"testing"
)

func TestLoadTemplates(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "check.md", "Check $1")
	write(t, dir, "other.md", header+"body")
	write(t, dir, "nested/more.md", "more")
	write(t, dir, "ignored.txt", "skip")
	bad := write(t, dir, "bad.md", "---\ninvalid: [\n---\ntext")
	templates, d := LoadTemplates(dir)
	if len(templates) != 2 || templates["check"].Content != "Check $1" || templates["other"].Content != "body" || len(d) != 1 || d[0].Path != bad {
		t.Fatal(templates, d)
	}
	if _, d := LoadTemplates(dir + "/missing"); len(d) != 0 {
		t.Fatal(d)
	}
}

func TestParseArgs(t *testing.T) {
	for in, want := range map[string][]string{
		`agent "tool errors" ""`:   {"agent", "tool errors", ""},
		`'a b' don't C:\work\tovi`: {"a b", "don't", `C:\work\tovi`},
		`"say \"hi\""`:             {`say "hi"`},
		`"open quote`:              {`"open`, "quote"},
		"α\nβ\tγ":                  {"α", "β", "γ"},
		"  ":                       nil,
	} {
		if got := parseArgs(in); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestExpandTemplate(t *testing.T) {
	for _, tc := range []struct{ body, in, want string }{
		{"$1|$2|$10|$11", "/check a b c d e f g h i j", "a|b|j|"},
		{"$@ vs $ARGUMENTS", "/check \"x y\" $1", "x y $1 vs x y $1"},
		{"${1:-fallback} ${@:-all} ${ARGUMENTS:-none}", "/check", "fallback all none"},
		{"${@:2:2}|${@:0}|${@:3}", "/check a b c d", "b c|a b c d|c d"},
		{"${@:-no args} ${1:-empty} ${@:2}", "/check \"\"", "no args empty "},
		{"${@:1:0}|${@:20}|${@:2}", "/check a b", "||b"},
		{"keep", "/check ignored", "keep"},
		{"$1", "/check\n/check", "/check"},
		{"unused", "/tmp/path", "/tmp/path"},
		{"unused", "hello", "hello"},
	} {
		if got := ExpandTemplate(tc.in, map[string]PromptTemplate{"check": {Content: tc.body}}); got != tc.want {
			t.Errorf("%+v: %q", tc, got)
		}
	}
}
