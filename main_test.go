package main

import (
	"bytes"
	"strings"
	"testing"
)

func runCLI(args []string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(args, strings.NewReader(""), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{{}, {"--help"}, {"-h"}} {
		code, out, errOut := runCLI(args)
		if code != 0 || errOut != "" {
			t.Errorf("args %q: exit %d, stderr %q", args, code, errOut)
		}
		for _, text := range []string{"Usage:", "tovi", "--help", "--version"} {
			if !strings.Contains(out, text) {
				t.Errorf("args %q: missing %q in help %q", args, text, out)
			}
		}
	}
}

func TestVersion(t *testing.T) {
	for _, flag := range []string{"--version", "-v"} {
		code, out, errOut := runCLI([]string{flag})
		if code != 0 || out != "tovi 0.0.1-dev\n" || errOut != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", flag, code, out, errOut)
		}
	}
}

func TestInvalidArgument(t *testing.T) {
	for _, arg := range []string{"--unknown", "hello"} {
		code, out, errOut := runCLI([]string{arg})
		if code != 2 || out != "" || !strings.Contains(errOut, arg) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", arg, code, out, errOut)
		}
	}
}
