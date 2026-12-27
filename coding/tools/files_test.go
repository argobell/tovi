package tools

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
)

func TestRead(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, ".a", "")
	put(t, dir, "b", "hello\ncafé\nworld")
	if err := os.Mkdir(filepath.Join(dir, "c"), 0755); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "c/child", "nested")
	put(t, dir, "c/crlf", "one\r\ntwo\r\n")
	for _, tt := range []struct{ args, want string }{
		{`{"path":"."}`, ".a\nb\nc/"},
		{`{"path":".","offset":2,"limit":1}`, "b"},
		{`{"path":".a"}`, ""},
		{`{"path":"b"}`, "hello\ncafé\nworld"},
		{`{"path":"b","offset":2,"limit":1}`, "café"},
		{`{"path":"b","offset":3}`, "world"},
		{`{"path":"c/crlf","limit":1}`, "one"},
	} {
		got := run(t, Read(dir), tt.args)
		if got.IsError || strings.Split(got.Text(), "\n\n[")[0] != tt.want {
			t.Errorf("%s: %q", tt.args, got.Text())
		}
	}
}

func TestReadLimits(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "lines", strings.Repeat("a\n", 2000)+"last")
	put(t, dir, "bytes", "first\n"+strings.Repeat("€", 18000))
	for _, tt := range []struct{ name, hint string }{{"lines", "offset=2001"}, {"bytes", "offset=2"}} {
		got := run(t, Read(dir), `{"path":"`+tt.name+`"}`)
		if got.IsError || !strings.Contains(got.Text(), tt.hint) || strings.Contains(got.Text(), "last") {
			t.Errorf("%s: missing continuation", tt.name)
		}
	}
	if got := run(t, Read(dir), `{"path":"bytes","offset":2}`); !got.IsError {
		t.Error("oversized line returned without error")
	}
}

func TestReadErrors(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "bin", "a\x00b")
	put(t, dir, "bad", "bad\xff")
	put(t, dir, "text", "one")
	put(t, dir, "large", "GIF89a"+strings.Repeat("a", 5<<20))
	for _, args := range []string{`{}`, `{"path":"missing"}`, `{"path":"bin"}`, `{"path":"bad"}`, `{"path":"large"}`, `{"path":"text","offset":2}`, `{"path":"text","offset":0}`, `{"path":"text","limit":0}`} {
		if got := run(t, Read(dir), args); !got.IsError || got.Text() == "" {
			t.Errorf("expected failure for %s", args)
		}
	}
}

func TestReadImageInLoop(t *testing.T) {
	dir := t.TempDir()
	data := "\x89PNG\r\n\x1a\n"
	put(t, dir, "picture", data)
	call := ai.ToolCall{ID: "1", Name: "read", Arguments: jsontext.Value(`{"path":"picture"}`)}
	p := fakeProvider("done", call)
	a := agent.New(agent.Config{Provider: p, Model: ai.Model{ID: "test", SupportsImages: true}, Tools: []agent.Tool{Read(dir)}})
	if _, err := a.Prompt(t.Context(), ai.Text("Look")); err != nil {
		t.Fatal(err)
	}
	got := p.Calls[1].Messages[2].(ai.ToolResultMessage)
	if got.IsError || len(got.Content) != 1 || got.Content[0] != ai.Image([]byte(data), "image/png") {
		t.Fatalf("image result: %+v", got)
	}
}

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	for _, value := range []string{"café", "new", ""} {
		got := run(t, Write(dir), `{"path":"sub/file","content":"`+value+`"}`)
		var d WriteDetails
		if err := json.Unmarshal(got.Details, &d); err != nil || d.Bytes != len(value) || d.Path != "sub/file" {
			t.Fatalf("write details %s: %v", got.Details, err)
		}
		if got.IsError || contents(t, dir, "sub/file") != value {
			t.Fatalf("write %q: %s", value, got.Text())
		}
	}
	for _, args := range []string{`{"path":"sub/file"}`, `{"path":"sub/file","content":null}`, `{"content":"hello"}`, `{"path":"sub/file","content":"x","extra":true}`} {
		if !run(t, Write(dir), args).IsError {
			t.Errorf("accepted %s", args)
		}
	}
}

func TestEditOriginal(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "f", "\ufeffone\r\ntwo\r\nthree\r\nfour\r\n")
	got := run(t, Edit(dir), `{"path":"f","edits":[
		{"oldText":"four","newText":"two"},
		{"oldText":"two\nthree","newText":"four\nfive"}
	]}`)
	if got.IsError || contents(t, dir, "f") != "\ufeffone\r\nfour\r\nfive\r\ntwo\r\n" {
		t.Fatalf("edit: %s, file: %q", got.Text(), contents(t, dir, "f"))
	}
	var details EditDetails
	if err := json.Unmarshal(got.Details, &details); err != nil || details.Edits != 2 || details.FirstChangedLine != 2 || details.Summary != got.Text() {
		t.Fatalf("details: %s, %v", got.Details, err)
	}
	if got := run(t, Edit(dir), `{"path":"f","edits":[{"oldText":"five\n","newText":""}]}`); got.IsError || contents(t, dir, "f") != "\ufeffone\r\nfour\r\ntwo\r\n" {
		t.Fatalf("delete: %s", got.Text())
	}
}

func TestEditPreservesUntouchedLines(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "f", "one\r\ntwo\r\nthree\n")
	r := run(t, Edit(dir), `{"path":"f","edits":[{"oldText":"one\ntwo","newText":"one\nnew"}]}`)
	if r.IsError || contents(t, dir, "f") != "one\r\nnew\r\nthree\n" || !strings.Contains(string(r.Details), `"firstChangedLine":2`) {
		t.Fatalf("file: %q, details: %s", contents(t, dir, "f"), r.Details)
	}
}

func TestEditLastLine(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "f", "one\ntwo\r\nthree")
	r := run(t, Edit(dir), `{"path":"f","edits":[{"oldText":"three","newText":"three\nfour"}]}`)
	if r.IsError || contents(t, dir, "f") != "one\ntwo\r\nthree\r\nfour" {
		t.Fatalf("edit: %s, file: %q", r.Text(), contents(t, dir, "f"))
	}
}

func TestInvalidEditLeavesFileAlone(t *testing.T) {
	dir := t.TempDir()
	const original = "abc abcdef aaa"
	put(t, dir, "f", original)
	for _, edits := range []string{
		`[]`,
		`[{"oldText":"","newText":"x"}]`,
		`[{"oldText":"def"}]`,
		`[{"oldText":"def","newText":"def"}]`,
		`[{"oldText":"abc","newText":"x"}]`,
		`[{"oldText":"aa","newText":"x"}]`,
		`[{"oldText":"def","newText":"x"},{"oldText":"x","newText":"y"}]`,
		`[{"oldText":"cde","newText":"x"},{"oldText":"ef","newText":"y"}]`,
	} {
		got := run(t, Edit(dir), `{"path":"f","edits":`+edits+`}`)
		if !got.IsError || contents(t, dir, "f") != original {
			t.Errorf("expected rejection: %s, got %q", edits, got.Text())
		}
	}
}

func TestEditReadText(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "f", "\ufeffone\r\ntwo\nthree\n")
	read := run(t, Read(dir), `{"path":"f"}`)
	if read.Text() != "one\ntwo\nthree" {
		t.Fatalf("read: %q", read.Text())
	}
	r := run(t, Edit(dir), `{"path":"f","edits":[{"oldText":"two\nthree","newText":"x\ny"},{"oldText":"one","newText":"a\nb"}]}`)
	if r.IsError || contents(t, dir, "f") != "\ufeffa\r\nb\r\nx\ny\n" {
		t.Fatalf("edit: %q, file: %q", r.Text(), contents(t, dir, "f"))
	}
	const repeated = "a\r\nb\r\na\nb\n"
	put(t, dir, "f", repeated)
	r = run(t, Edit(dir), `{"path":"f","edits":[{"oldText":"a\nb","newText":"x"}]}`)
	if !r.IsError || contents(t, dir, "f") != repeated {
		t.Fatal("ambiguous edit changed the file")
	}
}

func TestFileTargets(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "f", "original")
	if !run(t, Write(dir), `{"path":"f/","content":"new"}`).IsError || contents(t, dir, "f") != "original" {
		t.Fatal("accepted a trailing separator")
	}
	if runtime.GOOS == "windows" {
		return
	}
	link := filepath.Join(dir, "dangling")
	if err := os.Symlink("missing", link); err != nil {
		t.Fatal(err)
	}
	if !run(t, Write(dir), `{"path":"dangling","content":"new"}`).IsError {
		t.Fatal("overwrote a dangling link")
	}
	if target, err := os.Readlink(link); err != nil || target != "missing" {
		t.Fatalf("dangling link: %q, %v", target, err)
	}
	if !run(t, Write(dir), `{"path":"/dev/null","content":""}`).IsError ||
		!run(t, Edit(dir), `{"path":"/dev/null","edits":[{"oldText":"x","newText":"y"}]}`).IsError {
		t.Fatal("accepted a device")
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub/dir"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"link": "sub/dir", "alias": "sub/f"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if r := run(t, Write(dir), `{"path":"link/../f","content":"new"}`); r.IsError || contents(t, dir, "f") != "original" {
		t.Fatalf("wrong target: %s", r.Text())
	}
	if err := os.Chmod(filepath.Join(dir, "sub/f"), 0751); err != nil {
		t.Fatal(err)
	}
	r := run(t, Edit(dir), `{"path":"alias","edits":[{"oldText":"new","newText":"done"}]}`)
	fi, err := os.Stat(filepath.Join(dir, "sub/f"))
	if r.IsError || err != nil || fi.Mode().Perm() != 0751 || contents(t, dir, "sub/f") != "done" {
		t.Fatalf("target or mode changed: %v, %s", err, r.Text())
	}
}

func TestEditSummary(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "data(1 replacements).go", "old")
	r := run(t, Edit(dir), `{"path":"data(1 replacements).go","edits":[{"oldText":"old","newText":"new"}]}`)
	if r.Text() != "Edited data(1 replacements).go at line 1 (1 replacement)" {
		t.Fatal(r.Text())
	}
}
