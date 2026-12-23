package tools

import (
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
)

func TestRead(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, ".a", "")
	put(t, dir, "b", "hello\n你好\nworld")
	if err := os.Mkdir(filepath.Join(dir, "c"), 0755); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "c/child", "nested")
	put(t, dir, "c/crlf", "one\r\ntwo\r\n")
	for _, tt := range []struct{ args, want string }{
		{`{"path":"."}`, ".a\nb\nc/"},
		{`{"path":".","offset":2,"limit":1}`, "b"},
		{`{"path":".a"}`, ""},
		{`{"path":"b"}`, "hello\n你好\nworld"},
		{`{"path":"b","offset":2,"limit":1}`, "你好"},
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
	put(t, dir, "bytes", "first\n"+strings.Repeat("中", 18000))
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
	for _, value := range []string{"你好", "new", ""} {
		got := run(t, Write(dir), `{"path":"sub/file","content":"`+value+`"}`)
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
