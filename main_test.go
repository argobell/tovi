package main

import (
	"bytes"
	"strings"
	"testing"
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
			"-p, --print", "--mode <mode>", "--provider <name>", "--model <id>",
			"-t, --tools <names>", "Select tools to use", "--no-tools",
			"-h, --help", "-v, --version", "Examples:", "--tools read,edit", "git diff | tovi",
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
		{[]string{"--mode", "rpc", "hello"}, "unknown mode"},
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
