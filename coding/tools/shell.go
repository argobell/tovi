package tools

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
)

var errShellTimeout = errors.New("command timed out")

type ShellDetails struct {
	ExitCode        *int   `json:"exitCode,omitzero"`
	TimedOut        bool   `json:"timedOut"`
	Truncated       bool   `json:"truncated"`
	FullOutputPath  string `json:"fullOutputPath,omitzero"`
	FullOutputError string `json:"fullOutputError,omitzero"`
}

func (d ShellDetails) Log() string {
	switch {
	case d.FullOutputError != "":
		return "Could not save full output: " + d.FullOutputError
	case d.FullOutputPath != "":
		return "Full output: " + d.FullOutputPath
	}
	return ""
}

func (d ShellDetails) Output(text string) string {
	if log := d.Log(); log != "" {
		text = strings.TrimPrefix(text, "[Output truncated. "+log+"]\n")
	}
	if d.TimedOut {
		return strings.TrimSuffix(text, "\n[Command timed out]")
	}
	if d.ExitCode != nil && *d.ExitCode > 0 {
		return strings.TrimSuffix(text, fmt.Sprintf("\n[exit status %d]", *d.ExitCode))
	}
	return text
}

type shellInput struct {
	Command string   `json:"command"`
	Timeout *float64 `json:"timeout"`
}

func Bash(cwd string) agent.Tool {
	return shellTool(cwd, "Bash", bashCommand)
}

func bashCommand(ctx context.Context, command string) (*exec.Cmd, error) {
	path := "bash"
	if runtime.GOOS == "windows" {
		git, _ := exec.LookPath("git.exe")
		for _, root := range []string{
			filepath.Join(os.Getenv("ProgramFiles"), "Git"),
			filepath.Dir(filepath.Dir(git)),
		} {
			if !filepath.IsAbs(root) {
				continue
			}
			candidate := filepath.Join(root, "bin", "bash.exe")
			if _, err := os.Stat(candidate); err == nil {
				path = candidate
				break
			}
		}
	}
	return exec.CommandContext(ctx, path, "-c", command), nil
}

func PowerShell(cwd string) agent.Tool {
	return shellTool(cwd, "PowerShell", powerShellCommand)
}

func powerShellCommand(ctx context.Context, command string) (*exec.Cmd, error) {
	if runtime.GOOS != "windows" {
		return nil, errors.New("powershell is only available on Windows")
	}
	path, err := exec.LookPath("pwsh.exe")
	if err != nil {
		path = "powershell.exe"
	}
	command = "[Console]::OutputEncoding = [System.Text.Encoding]::UTF8\n" + command
	return exec.CommandContext(ctx, path, "-NoProfile", "-NonInteractive", "-Command", command), nil
}

func shellTool(cwd, name string, command func(context.Context, string) (*exec.Cmd, error)) agent.Tool {
	return tool[shellInput]{
		promptSnippet: "Execute " + name + " commands",
		definition: ai.Tool{
			Name:        strings.ToLower(name),
			Description: "Execute a " + name + " command in the current working directory. Returns combined stdout and stderr. Output is limited to the last 2000 lines or 50 KiB, whichever comes first. Truncated output includes a temporary file path when the full output was saved. Optionally provide a timeout in seconds.",
			Parameters: jsontext.Value(`{
				"type":"object","required":["command"],"additionalProperties":false,
				"properties":{
					"command":{"type":"string","minLength":1,"description":"Shell command to execute"},
					"timeout":{"type":"number","exclusiveMinimum":0,"description":"Timeout in seconds (optional, no default timeout)"}
				}
			}`),
		},
		execute: func(ctx context.Context, input shellInput, onUpdate func(agent.ToolResult)) (agent.ToolResult, error) {
			if strings.TrimSpace(input.Command) == "" {
				return agent.ToolResult{}, errors.New("command is required")
			}
			if input.Timeout != nil {
				d := time.Duration(*input.Timeout * float64(time.Second))
				if d <= 0 {
					return agent.ToolResult{}, errors.New("timeout must be a positive duration in seconds")
				}
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeoutCause(ctx, d, errShellTimeout)
				defer cancel()
			}
			cmd, err := command(ctx, input.Command)
			if err != nil {
				return agent.ToolResult{}, err
			}
			cmd.Dir = cwd
			return runCommand(ctx, cmd, onUpdate)
		},
	}
}

func runCommand(ctx context.Context, cmd *exec.Cmd, onUpdate func(agent.ToolResult)) (agent.ToolResult, error) {
	out := &outputAccumulator{onUpdate: onUpdate}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second
	err := runProcess(ctx, cmd)
	timedOut := context.Cause(ctx) == errShellTimeout
	if !timedOut && ctx.Err() != nil {
		out.close(true)
		return agent.ToolResult{}, ctx.Err()
	}
	if !timedOut && cmd.ProcessState == nil {
		return agent.ToolResult{}, err
	}
	return out.result(cmd.ProcessState.ExitCode(), timedOut, err), nil
}

type outputAccumulator struct {
	data     []byte
	newlines int
	pending  int
	file     *os.File
	logErr   error
	onUpdate func(agent.ToolResult)
}

func (o *outputAccumulator) close(discard bool) {
	if o.file != nil {
		o.logErr = errors.Join(o.logErr, o.file.Close())
		if discard || o.logErr != nil {
			os.Remove(o.file.Name())
		}
	}
}

func (o *outputAccumulator) result(exitCode int, timedOut bool, err error) agent.ToolResult {
	o.close(false)
	details := ShellDetails{ExitCode: &exitCode, TimedOut: timedOut, Truncated: o.truncated()}
	output := o.truncateTail()
	switch {
	case o.logErr != nil:
		details.FullOutputError = o.logErr.Error()
	case o.file != nil:
		details.FullOutputPath = o.file.Name()
	}
	if log := details.Log(); log != "" {
		output = "[Output truncated. " + log + "]\n" + output
	}
	if timedOut {
		output += "\n[Command timed out]"
	} else if err != nil {
		output += "\n[" + err.Error() + "]"
	}
	result := textResult(output)
	result.IsError = err != nil || timedOut
	result.Details, _ = json.Marshal(details)
	return result
}

func (o *outputAccumulator) truncated() bool { return o.file != nil || o.logErr != nil }

func (o *outputAccumulator) Write(p []byte) (int, error) {
	o.data = append(o.data, p...)
	logData := p
	if !o.truncated() {
		o.newlines += bytes.Count(p, []byte("\n"))
		extraLine := o.newlines == maxLines && o.data[len(o.data)-1] != '\n'
		if len(o.data) > maxBytes || o.newlines > maxLines || extraLine {
			o.file, o.logErr = os.CreateTemp("", "tovi-*.log")
			logData = o.data
		}
	}
	if o.file != nil && o.logErr == nil {
		_, o.logErr = o.file.Write(logData)
	}
	if o.onUpdate != nil && len(p) > 0 {
		chunk := o.data[len(o.data)-len(p)-o.pending:]
		last := len(chunk) - 1
		for last > 0 && !utf8.RuneStart(chunk[last]) {
			last--
		}
		o.pending = 0
		if !utf8.FullRune(chunk[last:]) {
			o.pending = len(chunk) - last
			chunk = chunk[:last]
		}
		if len(chunk) > 0 {
			o.onUpdate(textResult(strings.ToValidUTF8(string(chunk), "�")))
		}
	}
	if len(o.data) > maxBytes {
		o.data = o.data[len(o.data)-maxBytes:]
	}
	return len(p), nil
}

func (o *outputAccumulator) truncateTail() string {
	data := o.data
	if o.truncated() {
		newline := []byte("\n")
		lines := bytes.Count(bytes.TrimSuffix(data, newline), newline) + 1
		for ; lines > maxLines; lines-- {
			_, data, _ = bytes.Cut(data, newline)
		}
		for len(data) > 0 && !utf8.RuneStart(data[0]) {
			data = data[1:]
		}
	}
	return strings.ToValidUTF8(string(data), "�")
}
