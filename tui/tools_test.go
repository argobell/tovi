package tui

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding/tools"
)

func call(id, name, args string) ai.ToolCall {
	return ai.ToolCall{ID: id, Name: name, Arguments: jsontext.Value(args)}
}

func TestFileTools(t *testing.T) {
	p := withCalls(
		call("1", "write", `{"path":"a.txt","content":"a\nb\nc"}`),
		call("2", "edit", `{"path":"a.txt","edits":[{"oldText":"b","newText":"B"},{"oldText":"c","newText":"C"}]}`),
		call("3", "read", `{"path":"a.txt"}`),
		call("4", "oops", `{"key":42}`),
	)
	m, ch := testModel(t, p, "run")
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 42})
	settle(t, m, ch)
	got, err := os.ReadFile(filepath.Join(m.session.Header().CWD, "a.txt"))
	if err != nil || string(got) != "a\nB\nC" {
		t.Fatal(string(got), err)
	}
	for _, text := range []string{ansi.Strip(m.View().Content), m.transcript.plain()} {
		for _, want := range []string{"Write", "5 bytes", "Edit", "line 2", "2 replacements", "Read", "a.txt", "oops", `"key":42`, "Unknown tool", "finished"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q in %s", want, text)
			}
		}
		if strings.Contains(text, "Wrote") || strings.Contains(text, "Edited") || strings.Count(text, "a.txt") != 3 {
			t.Fatal(text)
		}
	}
	m.Update(ctrl('o'))
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Wrote 5 bytes") || !strings.Contains(view, "Edited a.txt") || !strings.Contains(view, "│ B") && !strings.Contains(view, "| B") {
		t.Fatal(view)
	}
	m.Update(ctrl('o'))
	if strings.Contains(m.View().Content, "Wrote") {
		t.Fatal("write stayed open")
	}
}

func TestShellPreview(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 44})
	ch := make(chan tea.Msg, 20)
	s := stream{send: func(msg tea.Msg) { ch <- msg }}
	c := call("exec", "bash", `{"command":"go test ./..."}`)
	s.event(agent.ToolExecutionStartEvent{ToolCallID: c.ID, ToolName: c.Name, Args: c.Arguments})
	m.Update(<-ch)
	update := func(id, data string) {
		s.event(agent.ToolExecutionUpdateEvent{ToolCallID: id, ToolName: c.Name, PartialResult: agent.ToolResult{Content: []ai.ToolResultContent{ai.Text(data)}}})
	}
	update(c.ID, strings.Repeat("x", 100000)+"\nzero\none\ntw")
	update("stale", "wrong")
	update(c.ID, "o\nthree\nfour\nfive\nsix\n")
	timeout := time.After(time.Second)
	for !strings.Contains(m.View().Content, "six") {
		select {
		case msg := <-ch:
			m.Update(msg)
		case <-timeout:
			t.Fatal(m.View().Content)
		}
	}
	got := ansi.Strip(m.View().Content)
	if !strings.Contains(got, "two") || strings.Contains(got, " one\n") || strings.Contains(got, "wrong") ||
		strings.Count(got, "go test ./...") != 1 || len(s.output) > previewBytes {
		t.Fatal(got)
	}
	m.Update(ctrl('o'))
	update(c.ID, "late preview")
	result := agent.ToolResult{Content: []ai.ToolResultContent{ai.Text("complete")}, Details: jsontext.Value(`{"exitCode":0}`)}
	s.event(agent.NewToolExecutionEndEvent(c, result))
	s.event(agent.MessageEndEvent{Message: result.Message(c)})
	for len(ch) > 0 {
		m.Update(<-ch)
	}
	got = ansi.Strip(m.View().Content)
	if strings.Count(got, "complete") != 1 || strings.Contains(got, "six") || !strings.Contains(got, "exit 0") || strings.Count(got, "go test ./...") != 1 {
		t.Fatal(got)
	}
	m.Update(ctrl('o'))
	if strings.Contains(m.View().Content, "complete") || strings.Contains(m.transcript.plain(), "complete") {
		t.Fatal("successful output leaked")
	}
}

func TestToolFailures(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 60})
	s := stream{send: func(msg tea.Msg) { m.Update(msg) }}
	a := call("a", "powershell", `{"command":"Get-Item file"}`)
	b := call("b", "read", `{"path":"skip.txt"}`)
	c := call("c", "bash", `{"command":"sleep 5"}`)
	s.event(agent.MessageEndEvent{Message: ai.NewAssistantMessage(a, b, c)})
	var lines strings.Builder
	for i := range 15 {
		fmt.Fprintf(&lines, "line-%02d\n", i)
	}
	for _, row := range []struct {
		call            ai.ToolCall
		output, details string
	}{
		{a, lines.String() + "\n[exit status 7]", `{"exitCode":7,"truncated":true,"fullOutputPath":"saved.log"}`},
		{c, "[Command timed out]", `{"exitCode":-1,"timedOut":true,"truncated":true,"fullOutputError":"disk full"}`},
		{b, "Tool call skipped: context canceled", ""},
	} {
		r := ai.NewToolResultMessage(row.call.ID, row.call.Name, ai.Text(row.output))
		r.IsError = true
		r.Details = jsontext.Value(row.details)
		s.event(agent.MessageEndEvent{Message: r})
	}
	for _, text := range []string{ansi.Strip(m.View().Content), m.transcript.plain()} {
		for _, want := range []string{"PowerShell", "Get-Item file", "exit 7", "line-05", "line-14", "truncated", "saved.log", "timed out", "disk full", "skip.txt", "skipped"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q in %s", want, text)
			}
		}
		if strings.Contains(text, "line-04") || strings.Count(text, "line-14") != 1 {
			t.Fatal(text)
		}
	}
	m.Update(ctrl('o'))
	if !strings.Contains(m.View().Content, "line-00") {
		t.Fatal(m.View().Content)
	}
}

type echoTool struct{}

func (echoTool) Definition() ai.Tool {
	return ai.Tool{Name: "echo", Description: "Echo", Parameters: jsontext.Value(`{"type":"object"}`)}
}
func (echoTool) Execute(context.Context, ai.ToolCall, func(agent.ToolResult)) (agent.ToolResult, error) {
	return agent.ToolResult{Content: []ai.ToolResultContent{ai.Text("custom answer")}}, nil
}

func withCalls(calls ...ai.ToolCall) *ai.FakeProvider {
	msg := ai.NewAssistantMessage()
	msg.StopReason = ai.StopToolUse
	for _, c := range calls {
		msg.Content = append(msg.Content, c)
	}
	return &ai.FakeProvider{Responses: []ai.FakeResponse{
		{Events: []ai.StreamEvent{ai.Done{Message: msg}}},
		{Events: []ai.StreamEvent{ai.TextDelta{Delta: "finished"}, ai.Done{}}},
	}}
}

func TestCustomTool(t *testing.T) {
	p := withCalls(call("1", "echo", `{"msg":"hello"}`))
	m, ch := testModel(t, p, "test", echoTool{})
	settle(t, m, ch)
	if got := m.transcript.plain(); !strings.Contains(got, `echo  {"msg":"hello"}`) || strings.Contains(got, "custom answer") {
		t.Fatal(got)
	}
	m.Update(ctrl('o'))
	if !strings.Contains(m.View().Content, "custom answer") {
		t.Fatal(m.View().Content)
	}
}

func TestToolHistory(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 32})
	s := stream{send: func(msg tea.Msg) { m.Update(msg) }}
	a := call("a", "read", `{"path":"a.png"}`)
	b := call("b", "read", `{"path":"b.txt"}`)
	msg := ai.NewAssistantMessage(ai.ThinkingContent{Thinking: "hidden"}, a, b)
	img := ai.Image([]byte("sensitive"), "image/png")
	for _, v := range []ai.Message{msg, ai.NewToolResultMessage("b", "read", ai.Text("body\x1b[2J\x1b]52;c;payload\a")), ai.NewToolResultMessage("a", "read", &img)} {
		s.event(agent.MessageEndEvent{Message: v})
	}
	m.Update(tea.PasteMsg{Content: "draft"})
	view := func() string { return ansi.Strip(m.View().Content) }
	for y, line := range strings.Split(view(), "\n") {
		if strings.Contains(line, "a.png") {
			m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: m.padding(), Y: y})
			break
		}
	}
	if !strings.Contains(view(), "image/png") || strings.Contains(view(), "body") {
		t.Fatal(view())
	}
	m.Update(ctrl('o'))
	m.Update(ctrl('o'))
	if !strings.Contains(view(), "body") || strings.Contains(view(), "hidden") {
		t.Fatal(view())
	}
	m.Update(ctrl('t'))
	if !strings.Contains(view(), "image/png") || !strings.Contains(view(), "hidden") {
		t.Fatal(view())
	}
	for _, word := range []string{img.Data, "payload", "\x1b[2J"} {
		if strings.Contains(m.View().Content+m.transcript.plain(), word) {
			t.Fatal("unsafe display", word)
		}
	}
	m.Update(entry{role: ai.Assistant, text: strings.Repeat("later\n", 32)})
	m.Update(key(tea.KeyPgUp))
	first := strings.Split(view(), "\n")[0]
	if !strings.Contains(view(), "ctrl+end") {
		t.Fatal("expected to be reading history")
	}
	m.Update(ctrl('o'))
	if strings.Split(view(), "\n")[0] != first || m.editor.text() != "draft" {
		t.Fatal(view())
	}
}

func TestInterruptedBatch(t *testing.T) {
	p := withCalls(call("a", "bash", `{"command":"printf 'ready-'; printf 'now\\n'; sleep 10"}`), call("b", "read", `{"path":"not-run.txt"}`))
	m, ch := testModel(t, p, "run")
	timeout := time.After(5 * time.Second)
	for !strings.Contains(m.View().Content, "ready-now") {
		select {
		case msg := <-ch:
			m.Update(msg)
		case <-timeout:
			t.Fatal(m.View().Content)
		}
	}
	m.Update(key(tea.KeyEsc))
	settle(t, m, ch)
	for _, got := range []string{ansi.Strip(m.View().Content), m.transcript.plain()} {
		for _, want := range []string{"cancelled", "ready-now", "skipped", "not-run.txt"} {
			if strings.Count(got, want) != 1 {
				t.Fatal(got)
			}
		}
	}
}

func TestShellCommands(t *testing.T) {
	slow := `{"command":"sleep 10","timeout":0.1}`
	name, cmd := "bash", `{"command":"printf 'real output'; exit 3"}`
	shell := tools.Bash(t.TempDir())
	if runtime.GOOS == "windows" {
		name, cmd = "powershell", `{"command":"Write-Output 'real output'; exit 3"}`
		shell = tools.PowerShell(t.TempDir())
		slow = `{"command":"Start-Sleep 10","timeout":0.1}`
	}
	p := withCalls(call("fail", name, cmd), call("slow", name, slow))
	m, ch := testModel(t, p, "run", shell)
	settle(t, m, ch)
	got := m.transcript.plain()
	for _, want := range []string{"exit 3", "\nreal output\n", "timed out", "finished"} {
		if !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
}

func TestTruncatedOutput(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TMP", t.TempDir())
	p := withCalls(call("long", "bash", `{"command":"for ((i=0; i<2010; i++)); do echo row-$i; done"}`))
	m, ch := testModel(t, p, "run")
	settle(t, m, ch)
	got := m.transcript.plain()
	if !strings.Contains(got, "truncated") || strings.Contains(got, "row-2009") {
		t.Fatal(got)
	}
	_, rest, ok := strings.Cut(got, "Full output: ")
	if !ok {
		t.Fatal(got)
	}
	path, _, _ := strings.Cut(rest, "\n")
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(data), "row-0\n") || !strings.HasSuffix(string(data), "row-2009\n") {
		t.Fatal(path, err)
	}
	m.Update(ctrl('o'))
	if !strings.Contains(m.View().Content, "row-2009") {
		t.Fatal(m.View().Content)
	}
}

func TestToolScroll(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 22})
	var history strings.Builder
	for i := range 40 {
		fmt.Fprintf(&history, "above %d\n", i)
	}
	m.Update(entry{role: ai.User, text: history.String()})
	m.Update(entry{role: ai.ToolResult, tool: &tool{id: "a", name: "read", arg: "example.go"}, text: strings.Repeat("detail\n", 30)})
	m.Update(entry{role: ai.Assistant, text: strings.Repeat("below\n", 20)})
	m.Update(tea.PasteMsg{Content: "draft"})
	m.Update(key(tea.KeyPgUp))
	view := func() string { return ansi.Strip(m.View().Content) }
	first := strings.Split(view(), "\n")[0]
	if !strings.Contains(first, "above") {
		t.Fatal(view())
	}
	for y, line := range strings.Split(view(), "\n") {
		if strings.Contains(line, "example.go") {
			m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: m.padding() + 3, Y: y})
			break
		}
	}
	if !strings.Contains(view(), "detail") || strings.Split(view(), "\n")[0] != first || !strings.Contains(view(), "draft") {
		t.Fatal(view())
	}
	m.Update(ctrl('o'))
	if strings.Contains(view(), "detail") || strings.Split(view(), "\n")[0] != first || !strings.Contains(view(), "draft") {
		t.Fatal(view())
	}
}

func TestNarrowToolHeader(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(tea.WindowSizeMsg{Width: 34, Height: 24})
	s := stream{send: func(msg tea.Msg) { m.Update(msg) }}
	c := call("a", "read", `{"path":"project/with  spaces/long/file.txt"}`)
	s.event(agent.MessageEndEvent{Message: ai.NewAssistantMessage(c)})
	s.event(agent.MessageEndEvent{Message: ai.NewToolResultMessage("a", "read", ai.Text("hello"))})
	if strings.Contains(m.View().Content, "file.txt") {
		t.Fatal("long path did not collapse")
	}
	m.Update(ctrl('o'))
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "with  spaces") || !strings.Contains(strings.Join(strings.Fields(v), ""), "file.txt") {
		t.Fatal(v)
	}
}

func BenchmarkShellUpdates(b *testing.B) {
	chunk := agent.ToolExecutionUpdateEvent{ToolCallID: "a", PartialResult: agent.ToolResult{Content: []ai.ToolResultContent{ai.Text("Running checks...\n")}}}
	start := agent.ToolExecutionStartEvent{ToolCallID: "a", ToolName: "bash", Args: jsontext.Value(`{"command":"go test ./..."}`)}
	end := agent.MessageEndEvent{Message: ai.NewToolResultMessage("a", "bash", ai.Text("ok"))}
	s := stream{send: func(tea.Msg) {}}
	b.ReportAllocs()
	for b.Loop() {
		s.event(start)
		for range 1000 {
			s.event(chunk)
		}
		s.flush()
		s.event(end)
	}
}

func TestFailureTailAnchor(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.resize(80, 17)
	var b strings.Builder
	for i := 1; i <= 50; i++ {
		fmt.Fprintf(&b, "log %02d\n", i)
	}
	m.Update(entry{role: ai.ToolResult, tool: &tool{name: "bash", failed: true}, text: b.String()})
	m.Update(entry{role: ai.Assistant, text: strings.Repeat("later\n", 15)})
	m.Update(key(tea.KeyPgUp))
	for range 3 {
		first, _, _ := strings.Cut(ansi.Strip(m.View().Content), "\n")
		if !strings.Contains(first, "log 43") {
			t.Fatal(first)
		}
		m.Update(ctrl('o'))
	}
}

func TestRunningToolOffscreen(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.cancel = func() {}
	m.started = time.Now()
	m.Update(ctrl('o'))
	m.Update(preview{entry{role: ai.ToolResult, tool: &tool{name: "bash", started: m.started}, text: strings.Repeat("progress\n", 50)}})
	for range 2 {
		got := ansi.Strip(m.View().Content)
		if !strings.Contains(got, "Bash") || !strings.Contains(got, "esc interrupt") {
			t.Fatal(got)
		}
		m.Update(key(tea.KeyPgUp))
	}
}

func TestMultilineCommand(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	s := stream{send: func(msg tea.Msg) { m.Update(msg) }}
	c := call("id", "bash", `{"command":"echo one\necho two"}`)
	s.event(agent.MessageEndEvent{Message: ai.NewAssistantMessage(c)})
	s.event(agent.MessageEndEvent{Message: ai.NewToolResultMessage(c.ID, c.Name, ai.Text("ok"))})
	m.Update(ctrl('o'))
	for _, got := range []string{ansi.Strip(m.View().Content), m.transcript.plain()} {
		if !strings.Contains(got, "echo one\n") || !strings.Contains(got, "echo two") || strings.Contains(got, "echo one echo two") {
			t.Fatal(got)
		}
	}
}

func TestToolDetails(t *testing.T) {
	var history messages
	write := ai.NewToolResultMessage("a", "write", ai.Text("saved"))
	write.Details = jsontext.Value(`{"path":"empty.txt","bytes":0}`)
	got := history.messageEntry(write)
	if got.tool.meta != "0 bytes" || got.tool.arg != "empty.txt" || got.text != "saved" {
		t.Fatal(got)
	}
	write.Details = nil
	if e := history.messageEntry(write); e.tool.meta != "" {
		t.Fatal("invented write count")
	}
	edit := ai.NewToolResultMessage("b", "edit", ai.Text("Edited a(1 replacements).go at line 2 (1 replacement)"))
	edit.Details = jsontext.Value(`{"path":"a(1 replacements).go","edits":1,"firstChangedLine":2}`)
	if e := history.messageEntry(edit); e.text != edit.Text() || e.tool.arg != "a(1 replacements).go" {
		t.Fatal(e)
	}
}

func TestToolOutputLines(t *testing.T) {
	m, _ := testModel(t, &ai.FakeProvider{}, "")
	m.Update(entry{role: ai.ToolResult, tool: &tool{name: "read", arg: "empty"}})
	m.Update(ctrl('o'))
	if !strings.Contains(m.View().Content, "No output") {
		t.Fatal(m.View().Content)
	}
	var b strings.Builder
	for i := range 10 {
		fmt.Fprintf(&b, "line-%02d\n", i)
	}
	b.WriteString("\n\n[exit status 1]")
	result := ai.NewToolResultMessage("a", "bash", ai.Text(b.String()))
	result.IsError = true
	result.Details = jsontext.Value(`{"exitCode":1}`)
	var history messages
	m.add(history.messageEntry(result))
	m.Update(ctrl('o'))
	for _, got := range []string{m.transcript.plain(), ansi.Strip(m.View().Content)} {
		if strings.Contains(got, "line-00") || !strings.Contains(got, "line-01") || !strings.Contains(got, "line-09") {
			t.Fatal(got)
		}
	}
}
