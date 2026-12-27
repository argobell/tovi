package main

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
	"github.com/argobell/tovi/coding/session"
)

func printSession(t *testing.T, cfg coding.Config) *coding.AgentSession {
	t.Helper()
	s, err := coding.NewAgentSession(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPrintFinalReply(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/input", []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	call := ai.ToolCall{ID: "1", Name: "read", Arguments: []byte(`{"path":"input"}`)}
	provider := &ai.FakeProvider{Responses: []ai.FakeResponse{
		{Events: []ai.StreamEvent{
			ai.TextDelta{Delta: "Reading"}, ai.ToolCallEnd{Call: call},
			ai.Done{Message: ai.AssistantMessage{StopReason: ai.StopToolUse}},
		}},
		{Events: []ai.StreamEvent{ai.ThinkingDelta{Delta: "hidden"}, ai.TextDelta{Delta: "**done**\n"}, ai.Done{}}},
	}}
	config := coding.Config{Provider: provider, Model: ai.Model{ID: "demo"}, CWD: dir}
	var out bytes.Buffer
	if err := runPrint(t.Context(), printSession(t, config), "Read input", "text", &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "**done**\n" || len(provider.Calls) != 2 {
		t.Fatalf("output %q, requests %d", out.String(), len(provider.Calls))
	}
	if got := provider.Calls[1].Messages[2].Text(); !strings.Contains(got, "hello") {
		t.Errorf("tool result %q", got)
	}
}

func TestPrintInputFailure(t *testing.T) {
	var out, stderr bytes.Buffer
	code := run([]string{"-p", "hello"}, iotest.ErrReader(errors.New("read failed")), &out, &stderr)
	if code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), "read failed") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
	}
}

func TestPrintCanceledInput(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readInput(ctx, reader); !errors.Is(err, context.Canceled) {
		t.Fatalf("readInput: %v", err)
	}
}

func TestPrintCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	err := runPrint(ctx, printSession(t, coding.Config{Provider: &ai.FakeProvider{}, Model: ai.Model{ID: "demo"}}), "hello", "text", &out)
	if !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatalf("error %v, output %q", err, out.String())
	}
}

func TestPrintCLI(t *testing.T) {
	for _, tt := range []struct {
		name, input, prompt, model, key string
		args, tools                     []string
	}{
		{"pipe", "hello\n", "hello", "default", "openai", []string{}, []string{"read", "write", "edit", "bash"}},
		{"literal skill", "/skill:review\n", "/skill:review", "default", "openai", []string{}, []string{"read", "write", "edit", "bash"}},
		{"redirect", "", "hello", "default", "openai", []string{"hello", "--no-tools"}, nil},
		{"text", "", "hello", "default", "openai", []string{"--mode", "text", "hello", "--no-tools"}, nil},
		{"combined", "  code\n", "  code\n\nreview", "custom", "deepseek", []string{"-p", "review", "--provider", "deepseek", "--model", "custom", "-t", "read,edit"}, []string{"read", "edit"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/"+tt.key+"/chat/completions" || r.Header.Get("Authorization") != "Bearer "+tt.key {
					t.Error("wrong endpoint or credential")
				}
				var req struct {
					Model    string `json:"model"`
					Messages []struct {
						Role    string         `json:"role"`
						Content jsontext.Value `json:"content"`
					} `json:"messages"`
					Tools []struct {
						Function ai.Tool `json:"function"`
					} `json:"tools"`
				}
				if err := json.UnmarshalRead(r.Body, &req); err != nil {
					t.Error(err)
					return
				}
				if req.Model != tt.model || len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[1].Role != "user" {
					t.Errorf("request: %+v", req)
					return
				}
				var parts []ai.TextContent
				err := json.Unmarshal(req.Messages[1].Content, &parts)
				if err != nil || len(parts) != 1 || parts[0].Text != tt.prompt {
					t.Errorf("user message %s", req.Messages[1].Content)
				}
				var names []string
				for _, tool := range req.Tools {
					names = append(names, tool.Function.Name)
				}
				if !slices.Equal(names, tt.tools) {
					t.Errorf("tools %v", names)
				}
				fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			t.Setenv("TOVI_PROVIDER", "openai")
			t.Setenv("TOVI_MODEL", "default")
			t.Setenv("OPENAI_API_KEY", "openai")
			t.Setenv("OPENAI_BASE_URL", server.URL+"/openai")
			t.Setenv("DEEPSEEK_API_KEY", "deepseek")
			t.Setenv("DEEPSEEK_BASE_URL", server.URL+"/deepseek")
			var out, stderr bytes.Buffer
			code := run(tt.args, strings.NewReader(tt.input), &out, &stderr)
			if code != 0 || out.String() != "ok\n" || stderr.Len() != 0 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
			}
		})
	}
}

func TestPrintJSONCLI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	t.Setenv("TOVI_PROVIDER", "openai")
	t.Setenv("TOVI_MODEL", "demo")
	t.Setenv("OPENAI_API_KEY", "test")
	t.Setenv("OPENAI_BASE_URL", server.URL)
	var out, stderr bytes.Buffer
	code := run([]string{"--mode", "json", "--no-tools"}, strings.NewReader("hello\n"), &out, &stderr)
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, &stderr)
	}
	events := checkStream(t, out.Bytes(), "session agent_start turn_start message_start message_end message_start message_update message_end turn_end agent_end")
	if !bytes.Contains(events["message_end"][0], []byte(`"text":"hello"`)) {
		t.Fatal(out.String())
	}
}

func TestPrintErrors(t *testing.T) {
	const errorBody = "private provider error details"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/length/chat/completions" {
			fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"partial"},"finish_reason":"length"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		http.Error(w, errorBody, http.StatusUnauthorized)
	}))
	defer server.Close()
	t.Setenv("TOVI_PROVIDER", "deepseek")
	t.Setenv("TOVI_MODEL", "test")
	t.Setenv("DEEPSEEK_API_KEY", "test")
	for _, tt := range []struct {
		path, output, message, reason string
	}{
		{"/length", "partial\n", "truncated", "length"},
		{"/failure", "", "401", "error"},
	} {
		t.Setenv("DEEPSEEK_BASE_URL", server.URL+tt.path)
		code, out, stderr := runCLI("--print", "test")
		if code != 1 || out != tt.output || !strings.Contains(stderr, tt.message) || strings.Contains(stderr, errorBody) {
			t.Errorf("exit %d, stdout %q, stderr %q", code, out, stderr)
		}
		code, out, stderr = runCLI("-p", "--mode=json", "test")
		if code != 1 || !strings.Contains(stderr, tt.message) || strings.Contains(out+stderr, errorBody) {
			t.Fatalf("exit %d, stdout %q, stderr %q", code, out, stderr)
		}
		if !strings.HasSuffix(out, `{"type":"turn_end","stopReason":"`+tt.reason+`"}`+"\n"+`{"type":"agent_end"}`+"\n") {
			t.Fatal(out)
		}
	}
}

func checkStream(t *testing.T, data []byte, want string) map[string][][]byte {
	t.Helper()
	lines := bytes.Split(data, []byte{'\n'})
	if len(lines[len(lines)-1]) != 0 {
		t.Fatal("missing final newline")
	}
	lines = lines[:len(lines)-1]
	events := make(map[string][][]byte)
	var types []string
	for _, line := range lines {
		var record struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatalf("invalid JSONL: %s: %v", line, err)
		}
		types = append(types, record.Type)
		events[record.Type] = append(events[record.Type], line)
	}
	if strings.Join(types, " ") != want {
		t.Fatalf("events %v, want %s", types, want)
	}
	return events
}

func TestPrintJSON(t *testing.T) {
	dir := t.TempDir()
	image := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("x"), 1<<20)...)
	if err := os.WriteFile(dir+"/input.png", image, 0600); err != nil {
		t.Fatal(err)
	}
	call := ai.ToolCall{ID: "a", Name: "read", Arguments: []byte(`{"path":"input.png"}`)}
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{
		{Events: []ai.StreamEvent{ai.Start{}, ai.ThinkingDelta{Delta: "check"}, ai.ToolCallEnd{Call: call},
			ai.Done{Message: ai.AssistantMessage{StopReason: ai.StopToolUse}}}},
		{Events: []ai.StreamEvent{ai.Start{}, ai.TextDelta{Delta: "ok\n世界"}, ai.Done{}}},
	}}
	history := session.New(dir)
	cfg := coding.Config{Provider: p, Model: ai.Model{ID: "demo"}, Session: history}
	var out bytes.Buffer
	if err := runPrint(t.Context(), printSession(t, cfg), "read\ninput", "json", &out); err != nil {
		t.Fatal(err)
	}
	events := checkStream(t, out.Bytes(), "session agent_start turn_start message_start message_end "+
		"message_start message_update message_update message_end tool_execution_start tool_execution_end "+
		"message_start message_end turn_end turn_start message_start message_update message_end turn_end agent_end")
	var h session.Header
	if err := json.Unmarshal(events["session"][0], &h); err != nil || h != history.Header() {
		t.Fatalf("wrong header %+v: %v", h, err)
	}
	body := []byte(ai.Image(image, "image/png").Data)
	if bytes.Count(out.Bytes(), body) != 1 || !slices.ContainsFunc(events["message_end"], func(line []byte) bool {
		return bytes.Contains(line, []byte(`"role":"toolResult"`)) && bytes.Contains(line, body)
	}) {
		t.Fatal("expected image data only in message_end")
	}
	delta := []byte(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"ok\n世界"}}`)
	if !slices.ContainsFunc(events["message_update"], func(line []byte) bool { return bytes.Equal(line, delta) }) {
		t.Fatal("missing text delta")
	}
}

type writeFunc func([]byte) (int, error)

func (f writeFunc) Write(p []byte) (int, error) { return f(p) }

func TestPrintWriteFailure(t *testing.T) {
	for _, at := range []string{"session", "tool_execution_start"} {
		dir := t.TempDir()
		call := ai.ToolCall{ID: "a", Name: "write", Arguments: []byte(`{"path":"out","content":"oops"}`)}
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Events: []ai.StreamEvent{
			ai.Start{}, ai.ToolCallEnd{Call: call}, ai.Done{Message: ai.AssistantMessage{StopReason: ai.StopToolUse}},
		}}}}
		cfg := coding.Config{Provider: p, Model: ai.Model{ID: "demo"}, CWD: dir}
		failed := false
		out := writeFunc(func(b []byte) (int, error) {
			if failed {
				t.Fatal("write after output failure")
			}
			if bytes.Contains(b, []byte(`"type":"`+at+`"`)) {
				failed = true
				return 0, io.ErrClosedPipe
			}
			return len(b), nil
		})
		err := runPrint(t.Context(), printSession(t, cfg), "write", "json", out)
		if !errors.Is(err, io.ErrClosedPipe) || at == "session" && len(p.Calls) != 0 {
			t.Fatalf("failure at %s: %v, requests %d", at, err, len(p.Calls))
		}
		if _, err := os.Stat(dir + "/out"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("tool ran after output failure: %v", err)
		}
	}
}

func TestPrintEncodingFailure(t *testing.T) {
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Events: []ai.StreamEvent{
		ai.Start{}, ai.ToolCallDelta{Index: -1}, ai.TextDelta{Delta: "never"}, ai.Done{},
	}}}}
	var out bytes.Buffer
	err := runPrint(t.Context(), printSession(t, coding.Config{Provider: p, Model: ai.Model{ID: "demo"}}), "go", "json", &out)
	if err == nil || !strings.Contains(err.Error(), "invalid tool call index") {
		t.Fatal(err)
	}
	checkStream(t, out.Bytes(), "session agent_start turn_start message_start message_end message_start")
}

func TestPrintJSONToolErrors(t *testing.T) {
	for _, reason := range []ai.StopReason{ai.StopToolUse, ai.StopLength} {
		call := ai.ToolCall{ID: "a", Name: "read", Arguments: []byte(`{"path":"missing"}`)}
		reply := ai.NewAssistantMessage(call)
		reply.StopReason = reason
		p := &ai.FakeProvider{Responses: []ai.FakeResponse{
			{Events: []ai.StreamEvent{ai.Start{}, ai.Done{Message: reply}}},
			{Events: []ai.StreamEvent{ai.Start{}, ai.TextDelta{Delta: "recovered"}, ai.Done{}}},
		}}
		var out bytes.Buffer
		cfg := coding.Config{Provider: p, Model: ai.Model{ID: "demo"}, CWD: t.TempDir()}
		err := runPrint(t.Context(), printSession(t, cfg), "read", "json", &out)
		stream := out.String()
		if strings.Count(stream, `"type":"message_end","message":{"role":"toolResult"`) != 1 || !strings.Contains(stream, `"isError":true`) {
			t.Fatal(stream)
		}
		if reason == ai.StopLength {
			if err == nil || strings.Contains(stream, "tool_execution_") || len(p.Calls) != 1 {
				t.Fatalf("truncated: %v, %s", err, stream)
			}
		} else if err != nil || !strings.Contains(stream, "tool_execution_end") || len(p.Calls) != 2 {
			t.Fatalf("recoverable: %v, %s", err, stream)
		}
	}
}

func TestPrintJSONCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := &ai.FakeProvider{Responses: []ai.FakeResponse{{Events: []ai.StreamEvent{
		ai.Start{}, ai.TextDelta{Delta: "first"}, ai.TextDelta{Delta: "never"}, ai.Done{},
	}}}}
	var out bytes.Buffer
	writer := writeFunc(func(b []byte) (int, error) {
		if bytes.Contains(b, []byte(agent.MessageUpdate)) {
			cancel()
		}
		return out.Write(b)
	})
	err := runPrint(ctx, printSession(t, coding.Config{Provider: p, Model: ai.Model{ID: "demo"}}), "go", "json", writer)
	if !errors.Is(err, context.Canceled) || strings.Contains(out.String(), "never") || !strings.Contains(out.String(), `"stopReason":"aborted"`) {
		t.Fatalf("output %s, err %v", &out, err)
	}
	checkStream(t, out.Bytes(), "session agent_start turn_start message_start message_end message_start message_update message_end turn_end agent_end")
}

func TestPowerShellSelection(t *testing.T) {
	selected, err := selectTools([]string{"powershell"}, false)
	if runtime.GOOS == "windows" {
		if err != nil || len(selected) != 1 || selected[0].Definition().Name != "powershell" {
			t.Fatalf("tools %v, error %v", selected, err)
		}
	} else if err == nil {
		t.Error("expected powershell to require Windows")
	}
}
