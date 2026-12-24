package session_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding/session"
)

func createSession(t *testing.T, dir string) *session.Session {
	t.Helper()
	s, err := session.Create(".", dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func appendMessage(t *testing.T, s *session.Session, m ai.Message) string {
	t.Helper()
	id, err := s.AppendMessage(m)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func openSession(t *testing.T, path string) *session.Session {
	t.Helper()
	s, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestBranches(t *testing.T) {
	for _, s := range []*session.Session{session.New("."), createSession(t, t.TempDir())} {
		user := ai.NewUserMessage(ai.Text("Choose"))
		a := ai.NewAssistantMessage(ai.Text("A"))
		b := ai.NewAssistantMessage(ai.Text("B"))
		root := appendMessage(t, s, user)
		left := appendMessage(t, s, a)
		if err := s.Branch(root); err != nil {
			t.Fatal(err)
		}
		right := appendMessage(t, s, b)
		if err := s.Branch("missing"); err == nil || s.LeafID() != right {
			t.Fatalf("unknown branch: %v, leaf %q", err, s.LeafID())
		}
		if !reflect.DeepEqual(s.Messages(), []ai.Message{user, b}) {
			t.Fatal(s.Messages())
		}
		entries := s.Entries()
		if len(entries) != 3 || entries[0].ParentID != "" || entries[1].ParentID != root || entries[2].ParentID != root {
			t.Fatal(entries)
		}
		entries[0] = session.Entry{}
		if err := s.Branch(left); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(s.Messages(), []ai.Message{user, a}) {
			t.Fatal(s.Messages())
		}
		if err := s.Branch(""); err != nil || len(s.Messages()) != 0 {
			t.Fatalf("reset: %v, messages %v", err, s.Messages())
		}
		appendMessage(t, s, user)
		if s.Entries()[3].ParentID != "" || len(s.Messages()) != 1 {
			t.Fatal(s.Entries())
		}
	}
}

func TestReopenBranch(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	project := t.TempDir()
	s, err := session.Create(project, dir)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Header()
	path := filepath.Join(dir, h.ID+".jsonl")
	if _, err := session.Open(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("before first message: %v", err)
	}
	user := ai.NewUserMessage(ai.Text("Choose"))
	root := appendMessage(t, s, user)
	left := appendMessage(t, s, ai.NewAssistantMessage(ai.Text("A")))
	before := readFile(t, path)
	if h.Version != 1 || h.CWD != project || len(h.ID) != 32 || len(root) != 8 || h.Timestamp.IsZero() {
		t.Fatalf("header %+v, root %q", h, root)
	}
	lines := bytes.Split(before, []byte("\n"))
	if len(lines) != 4 || !bytes.Contains(lines[0], []byte(`"type":"session"`)) ||
		!bytes.Contains(lines[1], []byte(`"parentId":null`)) || !bytes.Contains(lines[1], []byte(`"type":"message"`)) ||
		!bytes.Contains(lines[1], []byte(`"message":{"role":"user"`)) {
		t.Fatalf("unexpected JSONL: %s", before)
	}
	if err := s.Branch(root); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, readFile(t, path)) || openSession(t, path).LeafID() != left {
		t.Fatal("navigation changed the saved branch")
	}
	b := ai.NewAssistantMessage(ai.Text("B"))
	right := appendMessage(t, s, b)
	restored := openSession(t, path)
	if !bytes.HasPrefix(readFile(t, path), before) || restored.Header() != h || restored.LeafID() != right ||
		!reflect.DeepEqual(restored.Entries(), s.Entries()) || !reflect.DeepEqual(restored.Messages(), []ai.Message{user, b}) {
		t.Fatal(restored.Entries())
	}
}

func TestRelativeSessionPath(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	t.Chdir(dir)
	s := createSession(t, "sessions")
	if !filepath.IsAbs(s.Header().CWD) {
		t.Fatalf("relative working directory %q", s.Header().CWD)
	}
	path := filepath.Join("sessions", s.Header().ID+".jsonl")
	t.Chdir(other)
	appendMessage(t, s, ai.NewUserMessage(ai.Text("Hello")))

	t.Chdir(dir)
	s = openSession(t, path)
	t.Chdir(other)
	id := appendMessage(t, s, ai.NewAssistantMessage(ai.Text("Hi")))
	if openSession(t, filepath.Join(dir, path)).LeafID() != id {
		t.Fatal("append did not reach the original file")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected session in second directory: %v", err)
	}
}

func TestOpenV1(t *testing.T) {
	const history = `{"type":"session","version":1,"id":"0123456789abcdef0123456789abcdef","timestamp":"2026-12-24T12:00:00Z","cwd":"."}
{"type":"message","id":"abcd1234","parentId":null,"timestamp":"2026-12-24T12:00:01Z","message":{"role":"user","content":[{"type":"text","text":"Hello"}],"timestamp":1798113601000}}
`
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte(history), 0600); err != nil {
		t.Fatal(err)
	}
	s := openSession(t, path)
	reply := ai.NewAssistantMessage(ai.Text("Hi"))
	appendMessage(t, s, &reply)
	s = openSession(t, path)
	if !bytes.HasPrefix(readFile(t, path), []byte(history)) || s.Entries()[1].ParentID != "abcd1234" ||
		s.Messages()[0].Text() != "Hello" || s.Messages()[1].Text() != "Hi" {
		t.Fatal(s.Entries())
	}
}

func TestResumeWithToolResult(t *testing.T) {
	dir := t.TempDir()
	s := createSession(t, dir)
	call := ai.ToolCall{ID: "a", Name: "read", Arguments: []byte(`{"path":"image.png"}`)}
	assistant := ai.NewAssistantMessage(ai.ThinkingContent{Thinking: "look", ThinkingSignature: "sig"}, call)
	assistant.StopReason = ai.StopToolUse
	assistant.Usage = &ai.Usage{Input: 10, Output: 2}
	result := ai.NewToolResultMessage("a", "read", ai.Image(make([]byte, 70<<10), "image/png"))
	result.Details = []byte(`{"n":9007199254740993}`)
	history := []ai.Message{ai.NewUserMessage(ai.Text("Inspect\nthis\u2028file")), assistant, result}
	for _, m := range history {
		appendMessage(t, s, m)
	}
	restored := openSession(t, filepath.Join(dir, s.Header().ID+".jsonl"))
	if !reflect.DeepEqual(restored.Messages(), history) {
		t.Fatal("messages changed after reopening")
	}
	provider := &ai.FakeProvider{Responses: []ai.FakeResponse{
		{Events: []ai.StreamEvent{ai.Start{}, ai.TextDelta{Delta: "done"}, ai.Done{}}},
	}}
	a := agent.New(agent.Config{Provider: provider})
	if err := a.ReplaceMessages(restored.Messages()); err != nil {
		t.Fatal(err)
	}
	reply, err := a.Continue(t.Context())
	if err != nil || reply.Text() != "done" || len(provider.Calls) != 1 || !reflect.DeepEqual(provider.Calls[0].Messages, history) {
		t.Fatalf("continue: %q, %v, calls %d", reply.Text(), err, len(provider.Calls))
	}
}

func TestIncompleteMessage(t *testing.T) {
	pending := ai.AssistantMessage{StopReason: ai.StopPending}
	for _, s := range []*session.Session{session.New("."), createSession(t, t.TempDir())} {
		for _, m := range []ai.Message{nil, (*ai.UserMessage)(nil), (*ai.AssistantMessage)(nil), pending, &pending} {
			if _, err := s.AppendMessage(m); err == nil || s.LeafID() != "" {
				t.Errorf("accepted incomplete message %#v", m)
			}
		}
		for _, reason := range []ai.StopReason{ai.StopAborted, ai.StopError} {
			appendMessage(t, s, ai.AssistantMessage{StopReason: reason})
		}
	}
}

func TestInvalidJSONMessage(t *testing.T) {
	dir := t.TempDir()
	s := createSession(t, dir)
	id := appendMessage(t, s, ai.NewUserMessage(ai.Text("Hello")))
	for _, m := range []ai.Message{
		ai.NewUserMessage((*ai.ImageContent)(nil)),
		ai.NewUserMessage(ai.Text("bad\xff")),
		ai.NewUserMessage(ai.Image([]byte("abc"), "text/plain")),
		ai.NewToolResultMessage("a", "read", ai.ImageContent{Data: "!", MIMEType: "image/png"}),
		ai.NewToolResultMessage("", "read", ai.Text("data")),
		ai.ToolResultMessage{ToolCallID: "a", ToolName: "read", Details: []byte("{")},
		ai.NewAssistantMessage(ai.ToolCall{ID: "a", Name: "read", Arguments: []byte("[]")}),
		ai.AssistantMessage{StopReason: "invalid"},
	} {
		if _, err := s.AppendMessage(m); err == nil {
			t.Errorf("accepted invalid message %#v", m)
		}
	}
	if s.LeafID() != id || len(s.Entries()) != 1 {
		t.Error("invalid message changed the session")
	}
	if saved := openSession(t, filepath.Join(dir, s.Header().ID+".jsonl")); len(saved.Entries()) != 1 {
		t.Fatal("invalid message reached disk")
	}
}

func TestAppendFailure(t *testing.T) {
	dir := t.TempDir()
	s := createSession(t, dir)
	path := filepath.Join(dir, s.Header().ID+".jsonl")
	m := ai.NewUserMessage(ai.Text("Hello"))
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendMessage(m); !errors.Is(err, os.ErrExist) || s.LeafID() != "" || string(readFile(t, path)) != "existing" {
		t.Fatalf("create: %v, leaf %q", err, s.LeafID())
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	id := appendMessage(t, s, m)
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendMessage(m); err == nil || s.LeafID() != id || len(s.Entries()) != 1 {
		t.Fatalf("append: %v, entries %v", err, s.Entries())
	}
}

func TestInvalidSession(t *testing.T) {
	dir := t.TempDir()
	s := createSession(t, dir)
	appendMessage(t, s, ai.NewUserMessage(ai.Text("Hello")))
	path := filepath.Join(dir, s.Header().ID+".jsonl")
	data := string(readFile(t, path))
	lines := strings.Split(data, "\n")
	for _, tt := range []struct{ data, want string }{
		{"", "line 1"},
		{strings.Replace(data, `"version":1`, `"version":2`, 1), "line 1"},
		{strings.Replace(data, `"parentId":null,`, "", 1), "line 2"},
		{strings.Replace(data, `"parentId":null`, `"parentId":""`, 1), "line 2"},
		{strings.Replace(data, `"parentId":null`, `"parentId":"missing"`, 1), "line 2"},
		{strings.Replace(data, `"role":"user"`, `"role":"unknown"`, 1), "line 2"},
		{strings.Replace(data, `"type":"message"`, `"type":"unknown"`, 1), "line 2"},
		{data + lines[1] + "\n", "line 3"},
		{"{", "line 1"},
		{data + "{\n", "line 3"},
		{data + "{\n" + lines[1], "line 3"},
		{data + "{bad", "line 3"},
		{data + `{"type":"message"}`, "line 3"},
		{data + `{"type":"message","id":"b","parentId":null,"timestamp":"2026-12-24T12:00:00Z"}`, "line 3"},
		{data + `{"type":"message","id":"b","parentId":null,"timestamp":"2026-12-24T12:00:00Z","other":1}`, "line 3"},
	} {
		if err := os.WriteFile(path, []byte(tt.data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := session.Open(path); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Fatalf("got %v, want %s for %s", err, tt.want, tt.data)
		}
	}
}

func TestInterruptedTail(t *testing.T) {
	dir := t.TempDir()
	s := createSession(t, dir)
	path := filepath.Join(dir, s.Header().ID+".jsonl")
	id := appendMessage(t, s, ai.NewUserMessage(ai.Text("Hello")))
	prefix := readFile(t, path)
	broken := append(bytes.Clone(prefix), `{"type":"message","id":"lost","message":{"role":"ass`...)
	if err := os.WriteFile(path, broken, 0600); err != nil {
		t.Fatal(err)
	}
	s = openSession(t, path)
	if s.LeafID() != id || !bytes.Equal(readFile(t, path), broken) {
		t.Fatal("opening changed the file or selected an incomplete entry")
	}
	next := appendMessage(t, s, ai.NewAssistantMessage(ai.Text("Hi")))
	saved := openSession(t, path)
	if !bytes.HasPrefix(readFile(t, path), prefix) || saved.LeafID() != next || saved.Entries()[1].ParentID != id {
		t.Fatal(saved.Entries())
	}
}

func TestRepairedTail(t *testing.T) {
	dir := t.TempDir()
	s := createSession(t, dir)
	path := filepath.Join(dir, s.Header().ID+".jsonl")
	appendMessage(t, s, ai.NewUserMessage(ai.Text("Hello")))
	prefix := readFile(t, path)
	appendMessage(t, s, ai.NewAssistantMessage(ai.Text("Hi")))
	complete := readFile(t, path)
	broken := append(prefix, `{"message":"`...)
	broken = append(broken, bytes.Repeat([]byte("x"), len(complete)-len(broken))...)
	if err := os.WriteFile(path, broken, 0600); err != nil {
		t.Fatal(err)
	}
	s = openSession(t, path)
	if err := os.WriteFile(path, complete, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendMessage(ai.NewAssistantMessage(ai.Text("again"))); err == nil || !bytes.Equal(readFile(t, path), complete) {
		t.Fatal("stale session replaced a repaired entry")
	}
}

func TestAppendAfterMissingNewline(t *testing.T) {
	dir := t.TempDir()
	s := createSession(t, dir)
	path := filepath.Join(dir, s.Header().ID+".jsonl")
	m := ai.NewUserMessage(ai.Text("Hello"))
	appendMessage(t, s, m)
	if err := os.WriteFile(path, bytes.TrimSuffix(readFile(t, path), []byte("\n")), 0600); err != nil {
		t.Fatal(err)
	}
	appendMessage(t, openSession(t, path), m)
	if !reflect.DeepEqual(openSession(t, path).Messages(), []ai.Message{m, m}) {
		t.Fatal("lost message after unterminated line")
	}
}
