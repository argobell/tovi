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

	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
)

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
	if err := runPrint(t.Context(), config, "Read input", &out); err != nil {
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
	err := runPrint(ctx, coding.Config{Provider: &ai.FakeProvider{}, Model: ai.Model{ID: "demo"}}, "hello", &out)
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

func TestPrintErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/length/chat/completions" {
			fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"partial"},"finish_reason":"length"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		http.Error(w, "private", http.StatusUnauthorized)
	}))
	defer server.Close()
	t.Setenv("TOVI_PROVIDER", "deepseek")
	t.Setenv("TOVI_MODEL", "test")
	t.Setenv("DEEPSEEK_API_KEY", "test")
	for _, tt := range []struct {
		path, output, message string
	}{
		{"/length", "partial\n", "truncated"},
		{"/failure", "", "401"},
	} {
		t.Setenv("DEEPSEEK_BASE_URL", server.URL+tt.path)
		code, out, stderr := runCLI("--print", "test")
		if code != 1 || out != tt.output || !strings.Contains(stderr, tt.message) || strings.Contains(stderr, "private") {
			t.Errorf("exit %d, stdout %q, stderr %q", code, out, stderr)
		}
	}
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
