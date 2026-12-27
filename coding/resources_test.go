package coding_test

import (
	"errors"
	"html"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
	"github.com/argobell/tovi/coding/session"
)

func resourceFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSessionResources(t *testing.T) {
	dir := t.TempDir()
	bad := resourceFile(t, dir, "skills/bad/SKILL.md", "missing")
	resourceFile(t, dir, "prompts/check.md", "Check $1")
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("ok"), answer("ok"), answer("ok")}}
	s := newSession(t, coding.Config{CWD: dir, Provider: p, SkillsDir: "skills", PromptsDir: "prompts"})
	d := s.Diagnostics()
	if len(d) != 1 || d[0].Path != bad {
		t.Fatal(d)
	}
	d[0].Path = ""
	if s.Diagnostics()[0].Path != bad {
		t.Fatal("mutable diagnostics")
	}
	var users []ai.UserMessage
	s.Subscribe(func(e coding.Event) {
		if end, ok := e.(agent.MessageEndEvent); ok {
			if msg, ok := end.Message.(ai.UserMessage); ok {
				users = append(users, msg)
			}
		}
		if e.Type() == agent.AgentStart {
			if _, err := s.Prompt(t.Context(), ai.Text("/check busy")); !errors.Is(err, agent.ErrBusy) {
				t.Error(err)
			}
		}
	})
	text := ai.Text("/check agent")
	image := ai.Image([]byte("abc"), "image/png")
	input := []ai.UserContent{text, image, text}
	signed := ai.TextContent{Text: "/check signed", TextSignature: "signature"}
	for _, blocks := range [][]ai.UserContent{input, {ai.Text("/skill:missing")}, {signed}} {
		if _, err := s.Prompt(t.Context(), blocks...); err != nil {
			t.Fatal(err)
		}
	}
	if len(p.Calls) != 3 || len(users) != 3 || input[0] != text || !reflect.DeepEqual(users[0].Content, ai.Blocks[ai.UserContent]{ai.Text("Check agent"), image, text}) || users[1].Text() != "/skill:missing" || users[2].Content[0] != signed {
		t.Fatal(users)
	}
	for i, msg := range users {
		if !reflect.DeepEqual(msg, p.Calls[i].Messages[2*i]) {
			t.Fatal(msg, p.Calls[i])
		}
	}
}

func TestSessionSystemPrompt(t *testing.T) {
	dir := t.TempDir()
	path := resourceFile(t, dir, "skills/review/SKILL.md", "---\ndescription: Review code\n---\nRead the diff.")
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{callTool("read", `{"path":"."}`), answer("ok")}}
	s := newSession(t, coding.Config{
		CWD: dir, Provider: p, SkillsDir: "skills",
		ProjectInstructions: []coding.ProjectInstruction{{Path: "AGENTS.md", Content: "Keep changes small."}},
	})
	if _, err := s.Prompt(t.Context(), ai.Text("hello")); err != nil {
		t.Fatal(err)
	}
	system := p.Calls[0].System
	if len(p.Calls) != 2 || p.Calls[1].System != system || strings.Contains(system, "Read the diff.") {
		t.Fatalf("requests %d, system %q", len(p.Calls), system)
	}
	for _, want := range []string{
		"You are Tovi", "- read: Read files and list directories", "Use read to inspect files and directories.",
		"Keep changes small.", "<name>review</name>", "<description>Review code</description>",
		"<location>" + html.EscapeString(path) + "</location>", "<cwd>\n" + html.EscapeString(filepath.ToSlash(dir)) + "\n</cwd>",
	} {
		if !strings.Contains(system, want) {
			t.Fatalf("system prompt missing %q: %s", want, system)
		}
	}
}

func TestTextPointerExpansion(t *testing.T) {
	dir := t.TempDir()
	resourceFile(t, dir, "prompts/check.md", "Check $1")
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("ok"), answer("ok")}}
	s := newSession(t, coding.Config{CWD: dir, Provider: p, PromptsDir: "prompts"})
	text := ai.Text("/check agent")
	signed := ai.TextContent{Text: "/check signed", TextSignature: "signature"}
	image := ai.Image([]byte("abc"), "image/png")
	input := []ai.UserContent{&text, image}
	s.FollowUp(&signed)
	if _, err := s.Prompt(t.Context(), input...); err != nil {
		t.Fatal(err)
	}
	messages := s.State().Messages
	want := ai.Blocks[ai.UserContent]{ai.Text("Check agent"), image}
	if !reflect.DeepEqual(messages[0].(ai.UserMessage).Content, want) || input[0] != &text || text.Text != "/check agent" {
		t.Fatal(messages[0], input)
	}
	if got := messages[2].(ai.UserMessage).Content[0]; got != &signed {
		t.Fatalf("changed signed text: %v", got)
	}
}

func TestSkillExpansionFallback(t *testing.T) {
	dir := t.TempDir()
	path := resourceFile(t, dir, "skills/review/SKILL.md", "---\ndescription: Review\n---\nCheck tests.")
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("ok"), answer("ok")}}
	s := newSession(t, coding.Config{CWD: dir, Provider: p, SkillsDir: "skills"})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	const command = "/skill:review tests"
	s.FollowUp(ai.Text(command))
	if _, err := s.Prompt(t.Context(), ai.Text(command)); err != nil {
		t.Fatal(err)
	}
	if len(s.Diagnostics()) != 0 || len(p.Calls) != 2 {
		t.Fatalf("diagnostics %v, calls %d", s.Diagnostics(), len(p.Calls))
	}
	for _, req := range p.Calls {
		if got := req.Messages[len(req.Messages)-1].Text(); got != command {
			t.Fatal(got)
		}
	}
}

func TestQueuedResources(t *testing.T) {
	dir := t.TempDir()
	const name = "skills/review/SKILL.md"
	const header = "---\ndescription: review\n---\n"
	path := resourceFile(t, dir, name, header+"old")
	resourceFile(t, dir, "prompts/check.md", "/skill:review $1")
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{callTool("read", `{"path":"missing"}`), answer("done"), answer("summary")}}
	s := newSession(t, coding.Config{CWD: dir, Provider: p, SkillsDir: "skills", PromptsDir: "prompts"})
	s.Subscribe(func(e coding.Event) {
		if e.Type() == agent.ToolExecutionStart {
			s.Steer(&ai.TextContent{Text: "/skill:review now"})
			s.FollowUp(ai.Text("/check later"))
			if err := os.WriteFile(path, []byte(header+"new"), 0600); err != nil {
				t.Error(err)
			}
		}
	})
	if _, err := s.Prompt(t.Context(), ai.Text("start")); err != nil {
		t.Fatal(err)
	}
	messages := s.State().Messages
	want := "<skill name=\"review\" location=\"" + path + "\">\nReferences are relative to " + filepath.Dir(path) + ".\n\nold\n</skill>\n\nnow"
	if len(p.Calls) != 3 || len(messages) != 7 || messages[3].Text() != want || messages[5].Text() != "/skill:review later" {
		t.Fatal(messages)
	}
}

func TestResourceReplay(t *testing.T) {
	history, path := fileSession(t)
	dir := history.Header().CWD
	resourceFile(t, dir, "prompts/check.md", "/next $1")
	resourceFile(t, dir, "prompts/next.md", "never expand again")
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("A"), answer("B"), answer("C")}}
	cfg := coding.Config{Session: history, Provider: p, PromptsDir: "prompts"}
	s := newSession(t, cfg)
	if _, err := s.Prompt(t.Context(), ai.Text("/check old")); err != nil {
		t.Fatal(err)
	}
	resourceFile(t, dir, "prompts/check.md", "updated $1")
	restored, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Entries()) != 2 || restored.Messages()[0].Text() != "/next old" {
		t.Fatal(restored.Messages())
	}
	cfg.Session = restored
	s = newSession(t, cfg)
	if _, err := s.Prompt(t.Context(), ai.Text("/check new")); err != nil {
		t.Fatal(err)
	}
	if got := p.Calls[1].Messages; len(got) != 3 || got[0].Text() != "/next old" || got[2].Text() != "updated new" {
		t.Fatal(got)
	}
	if err := restored.Branch(restored.Entries()[0].ID); err != nil {
		t.Fatal(err)
	}
	s = newSession(t, cfg)
	if _, err := s.Continue(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := p.Calls[2].Messages; len(got) != 1 || got[0].Text() != "/next old" {
		t.Fatal(got)
	}
}

func TestRestoredPrompt(t *testing.T) {
	dir := t.TempDir()
	resourceFile(t, dir, "prompts/first.md", "/second")
	resourceFile(t, dir, "prompts/second.md", "expanded twice")
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{answer("ok"), answer("ok"), answer("ok")}}
	s := newSession(t, coding.Config{Provider: p, CWD: dir, PromptsDir: "prompts"})
	s.Steer(ai.Text("/first"))
	text := s.TakeQueuedMessages().Steering[0].Text()
	if text != "/second" {
		t.Fatal(text)
	}
	s.Steer(coding.LiteralText(text))
	s.FollowUp(coding.LiteralText(text))
	if _, err := s.Prompt(t.Context(), coding.LiteralText(text)); err != nil {
		t.Fatal(err)
	}
	var users int
	for _, msg := range s.State().Messages {
		if u, ok := msg.(ai.UserMessage); ok {
			users++
			if !reflect.DeepEqual(u.Content, ai.Blocks[ai.UserContent]{ai.Text(text)}) {
				t.Fatal(u.Content)
			}
		}
	}
	if users != 3 {
		t.Fatal(users)
	}
}
