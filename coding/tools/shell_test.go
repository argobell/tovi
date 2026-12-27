package tools

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
)

func TestBash(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "f", "hello")
	tool := Bash(dir)
	var stream strings.Builder
	call := ai.ToolCall{Name: "bash", Arguments: jsontext.Value(`{"command":"cat f; printf '☀☂' >&2; exit 7"}`)}
	result, err := tool.Execute(t.Context(), call, func(r agent.ToolResult) { stream.WriteString(r.Text()) })
	if err != nil || !result.IsError || !strings.Contains(result.Text(), "hello☀☂") || stream.String() != "hello☀☂" || !strings.Contains(string(result.Details), `"exitCode":7`) {
		t.Fatalf("bash: %+v %q %v", result, stream.String(), err)
	}
	for _, args := range []string{`{}`, `{"command":"echo wrong","timeout":0}`, `{"command":"echo wrong","timeout":-1}`} {
		if !run(t, tool, args).IsError {
			t.Errorf("expected failure: %s", args)
		}
	}
}

func TestShellUpdates(t *testing.T) {
	var stream strings.Builder
	out := outputAccumulator{onUpdate: func(r agent.ToolResult) { stream.WriteString(r.Text()) }}
	for _, b := range []byte("✓€") {
		if _, err := out.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	if stream.String() != "✓€" || out.truncateTail() != stream.String() {
		t.Fatalf("stream: %q, tail: %q", stream.String(), out.truncateTail())
	}
}

func TestShellTimeout(t *testing.T) {
	dir := t.TempDir()
	got := run(t, Bash(dir), `{"command":"sleep 30","timeout":0.2}`)
	if !got.IsError || !strings.Contains(string(got.Details), `"timedOut":true`) {
		t.Fatalf("timeout: %+v", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err := Bash(dir).Execute(ctx, ai.ToolCall{Name: "bash", Arguments: jsontext.Value(`{"command":"sleep 30"}`)}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected outer deadline, got %v", err)
	}
}

func TestShellTimeoutKeepsLog(t *testing.T) {
	dir := t.TempDir()
	r := run(t, Bash(dir), `{"command":"printf '%060000d' 0; sleep 5","timeout":1}`)
	var details struct {
		Path     string `json:"fullOutputPath"`
		TimedOut bool   `json:"timedOut"`
	}
	if err := json.Unmarshal(r.Details, &details); err != nil || !r.IsError || !details.TimedOut {
		t.Fatalf("timeout: %s, %v", r.Details, err)
	}
	defer os.Remove(details.Path)
	if data, err := os.ReadFile(details.Path); err != nil || len(data) != 60000 {
		t.Fatalf("log: %d bytes, %v", len(data), err)
	}
}

func TestShellCancel(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	call := ai.ToolCall{Name: "bash", Arguments: jsontext.Value(`{"command":"(sleep 1; echo leaked > child) & echo started; wait"}`)}
	_, err := Bash(dir).Execute(ctx, call, func(agent.ToolResult) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "child")); !os.IsNotExist(err) {
		t.Fatal("child process survived cancellation")
	}
}

func TestShellTruncation(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ command, output string }{
		{"printf '%060000d' 0; echo end", strings.Repeat("0", 60000) + "end\n"},
		{"echo first; for ((i=0;i<2000;i++)); do echo end; done", "first\n" + strings.Repeat("end\n", 2000)},
		{"echo first; for ((i=1;i<2000;i++)); do echo end; done; printf end", "first\n" + strings.Repeat("end\n", 1999) + "end"},
	} {
		args, err := json.Marshal(map[string]string{"command": tc.command})
		if err != nil {
			t.Fatal(err)
		}
		result := run(t, Bash(dir), string(args))
		var details struct {
			Path      string `json:"fullOutputPath"`
			Truncated bool   `json:"truncated"`
		}
		if err := json.Unmarshal(result.Details, &details); err != nil || result.IsError || !details.Truncated || details.Path == "" {
			t.Fatalf("truncation: %s, %v", result.Details, err)
		}
		data, err := os.ReadFile(details.Path)
		os.Remove(details.Path)
		if err != nil || string(data) != tc.output {
			t.Fatalf("full log: %d %v", len(data), err)
		}
		want := strings.TrimPrefix(tc.output, "first\n")
		want = want[max(0, len(want)-maxBytes):]
		if _, tail, ok := strings.Cut(result.Text(), details.Path+"]\n"); !ok || tail != want {
			t.Errorf("bad tail: %d bytes", len(result.Text()))
		}
	}
}

func TestPowerShell(t *testing.T) {
	tool := PowerShell(t.TempDir())
	got := run(t, tool, `{"command":"Write-Output 'café'"}`)
	if runtime.GOOS != "windows" {
		if !got.IsError || !strings.Contains(got.Text(), "Windows") {
			t.Fatalf("unexpected platform support: %s", got.Text())
		}
		return
	}
	if got.IsError || strings.TrimSpace(got.Text()) != "café" {
		t.Fatalf("powershell: %s", got.Text())
	}
	if got := run(t, tool, `{"command":"exit 4"}`); !got.IsError || !strings.Contains(string(got.Details), `"exitCode":4`) {
		t.Fatalf("powershell exit: %+v", got)
	}
}

func TestShellTimeoutAfterExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a Unix process group")
	}
	dir := t.TempDir()
	r := run(t, Bash(dir), `{"command":"(sleep 0.6; echo leaked > child) &","timeout":0.15}`)
	if !r.IsError || !strings.Contains(string(r.Details), `"timedOut":true`) {
		t.Fatalf("timeout: %s", r.Details)
	}
	time.Sleep(650 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "child")); !os.IsNotExist(err) {
		t.Fatal("child survived its parent and the timeout")
	}
}

func TestShellLogFailure(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, filepath.Join(dir, "missing"))
	}
	r := run(t, Bash(dir), `{"command":"printf '%060000d' 0; echo end"}`)
	if r.IsError || len(r.Text()) > maxBytes+512 || !strings.HasSuffix(r.Text(), "end\n") ||
		!strings.Contains(string(r.Details), `"truncated":true`) || !strings.Contains(string(r.Details), "fullOutputError") {
		t.Fatalf("output size %d, details: %s", len(r.Text()), r.Details)
	}
}

func TestCanceledShellRemovesLog(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	call := ai.ToolCall{Name: "bash", Arguments: jsontext.Value(`{"command":"printf '%060000d' 0; sleep 5"}`)}
	size := 0
	_, err := Bash(dir).Execute(ctx, call, func(r agent.ToolResult) {
		size += len(r.Text())
		if size > maxBytes {
			cancel()
		}
	})
	logs, _ := filepath.Glob(filepath.Join(dir, "tovi-*.log"))
	if !errors.Is(err, context.Canceled) || len(logs) != 0 {
		t.Fatalf("canceled command: %v, logs: %v", err, logs)
	}
}

func TestShellOutput(t *testing.T) {
	const output = "one\n[exit status 7]\n\n"
	for _, timedOut := range []bool{false, true} {
		a := outputAccumulator{data: []byte(output), logErr: errors.New("disk full")}
		result := a.result(7, timedOut, errors.New("exit status 7"))
		var details ShellDetails
		if err := json.Unmarshal(result.Details, &details); err != nil || details.ExitCode == nil || *details.ExitCode != 7 || details.TimedOut != timedOut || details.FullOutputError != "disk full" {
			t.Fatalf("details %s: %v", result.Details, err)
		}
		if got := details.Output(result.Text()); got != output {
			t.Fatalf("output %q", got)
		}
	}
}
