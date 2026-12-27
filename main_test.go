package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func runCLI(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(args, strings.NewReader(""), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestHelp(t *testing.T) {
	t.Setenv("TOVI_MODEL", "custom-model")
	for _, args := range [][]string{{}, {"--help"}, {"-h"}} {
		code, out, errOut := runCLI(args...)
		if code != 0 || errOut != "" {
			t.Errorf("args %q: exit %d, stderr %q", args, code, errOut)
		}
		if strings.Contains(out, "custom-model") {
			t.Error("help includes the configured model")
		}
		for _, text := range []string{
			"Tovi — A minimal coding agent for your terminal.",
			"Usage:", "tovi [options] [prompt]", "Options:",
			"-p, --print", "--mode <mode>", "Output mode (text, json, rpc)", "--provider <name>", "--model <id>",
			"-t, --tools <names>", "Select tools to use", "--no-tools",
			"-h, --help", "-v, --version", "Examples:", "tovi \"Explain this project\"", "--tools read,edit", "git diff | tovi",
		} {
			var found bool
			_, out, found = strings.Cut(out, text)
			if !found {
				t.Fatalf("args %q: missing or misplaced %q", args, text)
			}
		}
	}
}

func TestVersion(t *testing.T) {
	for _, flag := range []string{"--version", "-v"} {
		code, out, errOut := runCLI(flag)
		if code != 0 || out != "tovi "+version+"\n" || errOut != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", flag, code, out, errOut)
		}
	}
}

func TestInvalidArgument(t *testing.T) {
	t.Setenv("TOVI_PROVIDER", "")
	t.Setenv("TOVI_MODEL", "")
	t.Setenv("OPENAI_API_KEY", "")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--unknown"}, "--unknown"},
		{[]string{"--mode", "invalid", "hello"}, "unknown mode"},
		{[]string{"--mode", "rpc", "hello"}, "--mode rpc cannot"},
		{[]string{"--mode", "rpc", "-p"}, "--mode rpc cannot"},
		{[]string{"--mode=", "hello"}, "unknown mode"},
		{[]string{"--mode", "json"}, "missing prompt"},
		{[]string{"--mode", "json", "hello"}, "no model specified"},
		{[]string{"-p", "hello", "-t", "read, read", "--model", "test"}, "duplicate"},
		{[]string{"-p", "hello", "-t", "", "--model", "test"}, "--tools"},
		{[]string{"-p"}, "missing prompt"},
		{[]string{"-p", "one", "two"}, "accepts at most 1 arg"},
		{[]string{"-p", "hello"}, "no model specified\nSet TOVI_MODEL or use --model <id>."},
		{[]string{"-p", "hello", "--model", "test"}, "OPENAI_API_KEY"},
		{[]string{"-p", "hello", "--provider", "none"}, "unknown provider \"none\"\nAvailable providers: openai, deepseek."},
		{[]string{"-p", "hello", "--tools", "read", "--no-tools"}, "[tools no-tools]"},
		{[]string{"-p", "hello", "-t", "read", "--no-tools=false"}, "[tools no-tools]"},
		{[]string{"-p", "hello", "--tools", "unknown"}, "unknown tool \"unknown\"\nAvailable tools: read, write, edit, bash"},
	} {
		code, out, errOut := runCLI(tt.args...)
		if code != 2 || out != "" || !strings.HasPrefix(errOut, "tovi: ") || !strings.Contains(errOut, tt.want) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", tt.args, code, out, errOut)
		}
	}
}

func TestInvalidBaseURL(t *testing.T) {
	t.Setenv("TOVI_MODEL", "test")
	for _, provider := range []string{"openai", "deepseek"} {
		prefix := strings.ToUpper(provider)
		t.Setenv(prefix+"_API_KEY", "test")
		for _, value := range []string{"://bad", "localhost:1234/v1", "ftp://localhost"} {
			t.Setenv(prefix+"_BASE_URL", value)
			code, out, stderr := runCLI("-p", "hello", "--provider", provider)
			if code != 2 || out != "" || !strings.Contains(stderr, prefix+"_BASE_URL") {
				t.Errorf("%s %q: exit %d, stdout %q, stderr %q", provider, value, code, out, stderr)
			}
		}
	}
}

func TestRPCProcess(t *testing.T) {
	if os.Getenv("TOVI_TEST_RPC_PROCESS") == "1" {
		os.Args = []string{"tovi", "--mode", "rpc", "--no-tools"}
		main()
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"hello"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	t.Setenv("TOVI_TEST_RPC_PROCESS", "1")
	t.Setenv("TOVI_PROVIDER", "openai")
	t.Setenv("TOVI_MODEL", "demo")
	t.Setenv("OPENAI_BASE_URL", server.URL)
	t.Setenv("OPENAI_API_KEY", "test")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRPCProcess$")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(out)
	send := func(command string) {
		t.Helper()
		if _, err := fmt.Fprintln(in, command); err != nil {
			t.Fatal(err)
		}
	}
	read := func(kind string) string {
		t.Helper()
		line, err := reader.ReadString('\n')
		var record struct {
			Type string `json:"type"`
		}
		if err != nil || json.Unmarshal([]byte(line), &record) != nil || record.Type != kind {
			t.Fatalf("expected %s, got %q (%v)", kind, line, err)
		}
		return line
	}
	send(`{"id":"a","type":"prompt","message":"Hi"}`)
	if line := read("response"); !strings.Contains(line, `"id":"a"`) || !strings.Contains(line, `"success":true`) {
		t.Fatal(line)
	}
	events := strings.Fields("agent_start turn_start message_start message_end message_start message_update message_end turn_end agent_end agent_settled")
	for _, kind := range events {
		read(kind)
	}
	send(`{"id":"b","type":"get_messages"}`)
	if line := read("response"); !strings.Contains(line, `"id":"b"`) || !strings.Contains(line, `"text":"hello"`) {
		t.Fatal(line)
	}
	for _, cmd := range []string{
		`{"type":"steer","message":"discard"}`,
		`{"type":"clear_queue"}`,
		`{"type":"follow_up","message":"next"}`,
		`{"type":"continue"}`,
	} {
		send(cmd)
		if line := read("response"); !strings.Contains(line, `"success":true`) {
			t.Fatal(line)
		}
	}
	for _, kind := range events {
		read(kind)
	}
	send(`{"type":"get_messages"}`)
	if line := read("response"); !strings.Contains(line, `"text":"next"`) || strings.Contains(line, "discard") {
		t.Fatal(line)
	}
	in.Close()
	if err := cmd.Wait(); err != nil || stderr.Len() != 0 {
		t.Fatalf("exit %v, stderr %q", err, stderr.String())
	}
}
