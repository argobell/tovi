package tui

import (
	"cmp"
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding/tools"
)

type tool struct {
	id, name, arg string
	started       time.Time
	meta, log     string
	failed        bool
}

func toolArgument(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(clean(text), "\n", " "), "\t", "    ")
}

func newTool(call ai.ToolCall) tool {
	var args struct {
		Path    string `json:"path"`
		Command string `json:"command"`
	}
	t := tool{id: call.ID, name: singleLine(call.Name)}
	switch call.Name {
	case "read", "write", "edit", "bash", "powershell":
		if json.Unmarshal(call.Arguments, &args) != nil {
			return t
		}
		if t.shell() {
			t.arg = clean(args.Command)
		} else {
			t.arg = toolArgument(args.Path)
		}
	default:
		t.arg = ansi.Truncate(toolArgument(string(call.Arguments)), 100, "...")
	}
	return t
}

func (t tool) label() string {
	switch t.name {
	case "read", "write", "edit", "bash":
		return strings.ToUpper(t.name[:1]) + t.name[1:]
	case "powershell":
		return "PowerShell"
	}
	return t.name
}

func (t tool) shell() bool { return t.name == "bash" || t.name == "powershell" }

func (s *stream) startTool(ev agent.ToolExecutionStartEvent) {
	t, ok := s.calls[ev.ToolCallID]
	if !ok {
		t = newTool(ai.ToolCall{ID: ev.ToolCallID, Name: ev.ToolName, Arguments: ev.Args})
	}
	t.started = time.Now()
	s.running = &t
	s.send(preview{entry{role: ai.ToolResult, tool: &t}})
}

const previewBytes = 50 << 10

func (s *stream) progress(ev agent.ToolExecutionUpdateEvent) {
	if s.running == nil || s.running.id != ev.ToolCallID {
		return
	}
	chunk := ev.PartialResult.Text()
	if chunk == "" {
		return
	}
	if len(chunk) >= previewBytes {
		s.output = s.output[:0]
		chunk = chunk[len(chunk)-previewBytes:]
	}
	s.output = append(s.output, chunk...)
	if len(s.output) > previewBytes {
		s.output = s.output[len(s.output)-previewBytes:]
	}
	for len(s.output) > 0 && !utf8.RuneStart(s.output[0]) {
		s.output = s.output[1:]
	}
	s.schedule()
}

func (s *stream) finishTool(e *entry) {
	t := e.tool
	if s.running == nil || s.running.id != t.id {
		return
	}
	t.arg = cmp.Or(t.arg, s.running.arg)
	if t.failed && s.ctx != nil && s.ctx.Err() != nil && t.meta == "" {
		t.meta = "cancelled"
		if len(s.output) > 0 {
			e.text = string(s.output)
		}
	}
	if t.shell() {
		t.meta = strings.TrimSpace(fmt.Sprintf("%s  %.2fs", t.meta, time.Since(s.running.started).Seconds()))
	}
	s.running = nil
	s.output = nil
}

func (s *messages) toolResult(v ai.ToolResultMessage) entry {
	t, ok := s.calls[v.ToolCallID]
	if !ok {
		t = tool{id: v.ToolCallID, name: singleLine(v.ToolName)}
	}
	delete(s.calls, v.ToolCallID)
	text := v.Text()
	t.failed = v.IsError
	switch {
	case t.shell():
		var d tools.ShellDetails
		if json.Unmarshal(v.Details, &d) == nil {
			switch {
			case d.TimedOut:
				t.meta = "timed out"
			case d.ExitCode != nil:
				t.meta = fmt.Sprintf("exit %d", *d.ExitCode)
			}
			if d.Truncated {
				t.meta = strings.TrimSpace(t.meta + "  truncated")
			}
			t.log = toolArgument(d.Log())
			text = d.Output(text)
		}
	case t.name == "edit" && !v.IsError:
		var d tools.EditDetails
		if json.Unmarshal(v.Details, &d) == nil && d.FirstChangedLine > 0 && d.Edits > 0 {
			t.arg = cmp.Or(toolArgument(d.Path), t.arg)
			t.meta = fmt.Sprintf("line %d  %s", d.FirstChangedLine, d.Replacements())
		}
	case t.name == "write" && !v.IsError:
		var d tools.WriteDetails
		if json.Unmarshal(v.Details, &d) == nil && d.Path != "" {
			t.arg = toolArgument(d.Path)
			t.meta = fmt.Sprintf("%d bytes", d.Bytes)
		}
	}
	for _, block := range v.Content {
		if img, ok := block.(*ai.ImageContent); ok && img != nil {
			block = *img
		}
		if img, ok := block.(ai.ImageContent); ok {
			text = strings.TrimPrefix(text+"\n"+singleLine(img.MIMEType), "\n")
		}
	}
	return entry{role: ai.ToolResult, tool: &t, text: text}
}

func lastLines(text string, n int) string {
	text = strings.TrimSuffix(text, "\n")
	end := len(text)
	for range n {
		i := strings.LastIndexByte(text[:end], '\n')
		if i < 0 {
			return text
		}
		end = i
	}
	return text[end+1:]
}

func (e entry) toolOutput() string {
	switch {
	case e.expanded:
		return strings.TrimSuffix(e.text, "\n")
	case !e.tool.started.IsZero():
		return lastLines(e.text, 5)
	case e.tool.failed:
		return lastLines(e.text, 10)
	}
	return ""
}

func (m *model) toolHeader(e entry) (string, bool) {
	s, t := &m.styles, e.tool
	icon := "✓"
	if s.ascii {
		icon = "+"
	}
	arrow := s.arrowFor(e.expanded)
	style := s.success
	meta := t.meta
	switch {
	case !t.started.IsZero():
		icon = m.spinner.View()
		style = s.prompt
		if t.shell() {
			meta = fmt.Sprintf("%.1fs", time.Since(t.started).Seconds())
		}
	case t.failed:
		icon = "✗"
		if s.ascii {
			icon = "!"
		}
		style = s.failure
	}
	left := style.Render(icon) + " " + s.tool.Render(t.label()) + "  "
	right := "  " + s.muted.Render(strings.TrimSpace(meta+"  "+arrow))
	w := m.transcript.view.Width()
	summary, _, multi := strings.Cut(t.arg, "\n")
	if multi {
		summary += " ..."
	}
	arg := ansi.Truncate(strings.ReplaceAll(summary, "\t", "    "), max(0, w-ansi.StringWidth(left)-ansi.StringWidth(right)), "...")
	return ansi.Truncate(left+arg+right, w, ""), multi || arg != t.arg
}

func (m *model) renderTool(index int, e entry) {
	t := &m.transcript
	header, clipped := m.toolHeader(e)
	t.appendLine(index, toolHeader, 0, header)
	bar := "  │ "
	if m.styles.ascii {
		bar = "  | "
	}
	if t.view.Width() <= 4 {
		bar = ""
	}
	prefix := m.styles.muted.Render(bar)
	if clipped && e.expanded {
		for i, line := range strings.Split(e.tool.arg, "\n") {
			t.appendLine(index, toolArg, i, prefix+strings.ReplaceAll(line, "\t", "    "))
		}
	}
	if e.tool.log != "" && (e.expanded || e.tool.failed) {
		t.appendLine(index, toolLog, 0, prefix+e.tool.log)
	}
	if e.expanded && e.text == "" && e.tool.log == "" && e.tool.started.IsZero() {
		t.appendLine(index, toolBody, 0, m.styles.muted.Render(bar+"No output"))
	}
	if out := e.toolOutput(); out != "" {
		offset := strings.Count(strings.TrimSuffix(e.text, "\n"), "\n") - strings.Count(out, "\n")
		for i, line := range strings.Split(out, "\n") {
			line = strings.ReplaceAll(line, "\t", "    ")
			if !e.expanded {
				line = ansi.Truncate(line, t.view.Width()-ansi.StringWidth(bar), "...")
			}
			t.appendLine(index, toolBody, offset+i, prefix+line)
		}
	}
}

func (e entry) writeTool(b *strings.Builder) {
	t := e.tool
	status := "ok"
	if t.failed {
		status = "error"
	}
	if strings.Contains(t.arg, "\n") {
		fmt.Fprintf(b, "  [%s] %s\n    %s\n", status, strings.TrimSpace(t.label()+"  "+t.meta), strings.ReplaceAll(t.arg, "\n", "\n    "))
	} else {
		fmt.Fprintf(b, "  [%s] %s\n", status, strings.TrimSpace(t.label()+"  "+t.arg+"  "+t.meta))
	}
	if t.log != "" {
		fmt.Fprintln(b, "   ", t.log)
	}
	if t.failed && e.text != "" {
		fmt.Fprintln(b, lastLines(e.text, 10))
	}
}
