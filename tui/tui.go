package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
)

type Options struct {
	Version string
	Model   string
	Prompt  string
}

func Run(ctx context.Context, session *coding.AgentSession, in io.Reader, out io.Writer, opts Options) error {
	ctx, cancel := context.WithCancel(ctx)
	m := newModel(ctx, session, opts)
	p := tea.NewProgram(m, tea.WithInput(in), tea.WithOutput(out), tea.WithContext(ctx), tea.WithoutSignalHandler())
	m.send = p.Send
	_, err := p.Run()
	cancel()
	m.work.Wait()
	if err != nil {
		return err
	}
	if text := m.transcript.plain(); text != "" {
		_, err = io.WriteString(out, text)
	}
	return err
}

type model struct {
	ctx                 context.Context
	session             *coding.AgentSession
	opts                Options
	send                func(tea.Msg)
	work                sync.WaitGroup
	cancel              context.CancelFunc
	started, lastClear  time.Time
	branchRequest       uint64
	quitting            bool
	spinner             spinner.Model
	notice, branch, cwd string
	width, height       int
	editor              editor
	transcript          transcript
	styles              styles
}

type clearMsg time.Time
type branchMsg struct {
	request uint64
	name    string
}
type doneMsg struct {
	err    error
	reason ai.StopReason
}

func newModel(ctx context.Context, s *coding.AgentSession, opts Options) *model {
	m := &model{ctx: ctx, session: s, opts: opts, editor: newEditor(), cwd: s.Header().CWD}
	if home, err := os.UserHomeDir(); err == nil {
		if m.cwd == home {
			m.cwd = "~"
		} else if strings.HasPrefix(m.cwd, home+string(os.PathSeparator)) {
			m.cwd = "~" + m.cwd[len(home):]
		}
	}
	var history messages
	for _, msg := range s.State().Messages {
		m.add(history.messageEntry(msg))
	}
	m.setStyles(true)
	return m
}

func (m *model) Init() tea.Cmd {
	var start tea.Cmd
	if strings.TrimSpace(m.opts.Prompt) != "" {
		m.editor.update(tea.PasteMsg{Content: m.opts.Prompt})
		start = m.start(m.editor.submit())
	}
	return tea.Batch(tea.RequestBackgroundColor, m.gitBranch(), start)
}

func (m *model) gitBranch() tea.Cmd {
	m.branchRequest++
	request := m.branchRequest
	return func() tea.Msg {
		cmd := exec.CommandContext(m.ctx, "git", "branch", "--show-current")
		cmd.Dir = m.session.Header().CWD
		out, _ := cmd.Output()
		return branchMsg{request, strings.TrimSpace(string(out))}
	}
}

type preview struct{ entry }

type stream struct {
	messages
	ctx            context.Context
	send           func(tea.Msg)
	prompt         string
	running        *tool
	output         []byte
	mu             sync.Mutex
	timer          *time.Timer
	text, thinking strings.Builder
	began          time.Time
	elapsed        time.Duration
}

func (s *stream) event(event coding.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch ev := event.(type) {
	case agent.ToolExecutionStartEvent:
		s.startTool(ev)
	case agent.ToolExecutionUpdateEvent:
		s.progress(ev)
	case agent.MessageUpdateEvent:
		switch d := ev.Event.(type) {
		case ai.ThinkingDelta:
			if partial := cmp.Or(d.Partial, ev.Message); partial != nil && len(partial.Content) > 0 {
				block, _ := thought(partial.Content[len(partial.Content)-1])
				if block.Redacted {
					return
				}
			}
			if s.began.IsZero() {
				s.began = time.Now()
			}
			s.thinking.WriteString(d.Delta)
		case ai.TextDelta:
			s.finishThinking()
			s.text.WriteString(d.Delta)
		default:
			s.finishThinking()
			return
		}
		s.schedule()
	case agent.MessageEndEvent:
		if ev.Message.Role() == ai.User && s.prompt != "" {
			s.send(entry{role: ai.User, text: s.prompt})
			s.prompt = ""
			return
		}
		if s.timer != nil {
			s.timer.Stop()
			s.timer = nil
		}
		e := s.messageEntry(ev.Message)
		if e.tool != nil {
			s.finishTool(&e)
		}
		if e.role == ai.Assistant {
			s.finishThinking()
			e.elapsed = s.elapsed
			if e.text == "" && (e.stop == ai.StopAborted || e.stop == ai.StopError) {
				e.text = s.text.String()
			}
			s.text.Reset()
			s.thinking.Reset()
			s.elapsed = 0
		}
		s.send(e)
	}
}

func (s *stream) finishThinking() {
	if !s.began.IsZero() {
		s.elapsed += time.Since(s.began)
		s.began = time.Time{}
	}
}

func (s *stream) schedule() {
	if s.timer == nil {
		s.timer = time.AfterFunc(time.Second/30, s.flush)
	}
}

func (s *stream) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer == nil {
		return
	}
	s.timer = nil
	if s.running != nil {
		s.send(preview{entry{role: ai.ToolResult, tool: s.running, text: lastLines(string(s.output), 2000)}})
		return
	}
	s.send(preview{entry{
		role: ai.Assistant, text: s.text.String(),
		thinking: s.thinking.String(), elapsed: s.elapsed,
	}})
}

func (m *model) start(prompt string) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	m.started = time.Now()
	animation := spinner.MiniDot
	if m.styles.ascii {
		animation = spinner.Line
	}
	m.spinner = spinner.New(spinner.WithSpinner(animation))
	m.work.Go(func() {
		defer cancel()
		stream := stream{send: m.send, prompt: prompt, ctx: ctx}
		unsubscribe := m.session.Subscribe(stream.event)
		reply, err := m.session.Prompt(ctx, ai.Text(prompt))
		unsubscribe()
		m.send(doneMsg{err, reply.StopReason})
	})
	return m.spinner.Tick
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer m.followBottom()
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
	case tea.BackgroundColorMsg:
		m.setStyles(msg.IsDark())
	case branchMsg:
		if msg.request == m.branchRequest {
			m.branch = msg.name
		}
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case clearMsg:
		if m.lastClear == time.Time(msg) {
			m.notice = ""
		}
	case tea.PasteMsg:
		m.lastClear = time.Time{}
		m.notice = m.editor.update(msg)
	case tea.ClipboardMsg:
		return m.Update(tea.PasteMsg{Content: msg.Content})
	case tea.MouseClickMsg:
		m.click(msg)
	case tea.MouseWheelMsg:
		m.scroll(msg)
	case preview:
		m.show(msg.entry)
	case entry:
		m.add(msg)
	case spinner.TickMsg:
		if m.cancel != nil {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
	case doneMsg:
		m.cancel = nil
		if m.lastClear.IsZero() {
			m.notice = ""
		}
		if m.quitting {
			return m, tea.Quit
		}
		switch {
		case errors.Is(msg.err, context.Canceled):
			m.add(entry{text: "Interrupted"})
		case msg.err != nil:
			m.add(entry{text: msg.err.Error()})
		case msg.reason == ai.StopLength:
			m.add(entry{text: "Response truncated at the model's output limit"})
		}
		return m, m.gitBranch()
	}
	return m, nil
}

const exitDelay = 1300 * time.Millisecond

func (m *model) key(k tea.KeyPressMsg) tea.Cmd {
	if m.quitting {
		return nil
	}
	m.notice = ""
	if k.String() == "ctrl+c" {
		if time.Since(m.lastClear) < exitDelay {
			if m.cancel == nil {
				return tea.Quit
			}
			m.quitting = true
			m.cancel()
			return nil
		}
		m.editor.clear()
		now := time.Now()
		m.lastClear = now
		m.notice = "Press Ctrl+C again to exit"
		return tea.Tick(exitDelay, func(time.Time) tea.Msg { return clearMsg(now) })
	}
	m.lastClear = time.Time{}
	switch k.String() {
	case "pgup", "pgdown":
		m.scroll(k)
		return nil
	case "ctrl+end":
		m.transcript.anchor = nil
		return nil
	case "ctrl+t":
		m.toggle(thinkingHeader)
		return nil
	case "ctrl+o":
		m.toggle(toolHeader)
		return nil
	case "ctrl+d":
		if m.cancel == nil && m.editor.Value() == "" {
			return tea.Quit
		}
	case "esc":
		if m.cancel != nil {
			m.cancel()
		}
		return nil
	case "enter", "ctrl+m":
		if m.cancel != nil {
			m.notice = "Task still running. Press Esc to interrupt."
		} else if prompt := m.editor.submit(); prompt != "" {
			return m.start(prompt)
		}
		return nil
	case "ctrl+shift+c":
		return m.editor.CopySelection()
	case "ctrl+v":
		return tea.ReadClipboard
	}
	m.notice = m.editor.update(k)
	return nil
}

func (m *model) resize(w, h int) {
	m.width, m.height = max(1, w), max(1, h)
	width := m.width - 2*m.padding()
	height := min(6, max(1, h-4))
	if width != m.transcript.view.Width() {
		m.reflow()
	} else if height == m.editor.MaxHeight {
		return
	}
	m.editor.lines = nil
	m.editor.MaxHeight = height
	gutter := 2
	if width < 4 {
		gutter = 0
	}
	m.editor.SetPromptFunc(gutter, func(info textarea.PromptInfo) string {
		if gutter == 0 {
			return ""
		}
		if info.LineNumber == 0 {
			return m.styles.arrow + " "
		}
		return "  "
	})
	m.editor.SetWidth(width)
	m.editor.Model, _ = m.editor.Model.Update(nil)
}

func (m *model) padding() int {
	if m.width >= 60 {
		return 2
	}
	return 0
}

func (m *model) layout() (height, footer int, rules, running bool) {
	height = m.height - m.editor.Height()
	footer = min(2, height)
	height -= footer
	rules = height >= 2
	if rules {
		height -= 2
	}
	running = m.cancel != nil && height > 0
	if running && m.transcript.live.tool != nil {
		top := m.transcript.top(height)
		running = m.transcript.base < top || m.transcript.base >= top+height
	}
	if running {
		height--
	}
	return
}

func (m *model) View() tea.View {
	v := tea.View{AltScreen: true, MouseMode: tea.MouseModeCellMotion}
	if m.width == 0 {
		return v
	}
	s := m.styles
	pad := m.padding()
	w := m.width - 2*pad
	h, footer, rules, running := m.layout()
	var rule string
	if rules {
		rule = s.rule.Render(strings.Repeat(s.line, w))
	}
	lines := make([]string, h, m.height)
	rows := m.transcript.rows
	top := m.transcript.top(h)
	copy(lines, rows[top:])
	if e := m.transcript.live; e.tool != nil && m.transcript.base >= top && m.transcript.base < top+h {
		lines[m.transcript.base-top], _ = m.toolHeader(e)
	}
	if running {
		label, start := "Working", m.started
		if t := m.transcript.live.tool; t != nil {
			label, start = t.label(), t.started
		}
		activity := fmt.Sprintf("%s %s  %ds", s.prompt.Render(m.spinner.View()), label, int(time.Since(start).Seconds()))
		lines = append(lines, activity)
	}
	if rule != "" {
		lines = append(lines, rule)
	}
	offset := len(lines)
	input, cursor := m.editor.render()
	lines = append(lines, input...)
	if rule != "" {
		lines = append(lines, rule)
	}
	if footer > 0 {
		lines = append(lines, m.status(w))
	}
	if footer == 2 {
		hint := "enter send"
		if m.cancel != nil {
			hint = "esc interrupt"
		}
		add := func(key string) {
			if len(hint)+len(key)+4 <= w {
				hint += "    " + key
			}
		}
		if m.transcript.anchor != nil {
			if m.cancel == nil {
				hint = "ctrl+end latest"
			} else {
				add("ctrl+end latest")
			}
		} else {
			if m.cancel == nil {
				add("shift+enter newline")
			}
			add("ctrl+t thinking")
		}
		add("ctrl+o tools")
		add("ctrl+c clear")
		lines = append(lines, s.muted.Render(cmp.Or(m.notice, hint)))
	}
	margin := strings.Repeat(" ", pad)
	for i, line := range lines {
		lines[i] = margin + ansi.Truncate(line, w, "")
	}
	v.Content = strings.Join(lines, "\n")
	v.Cursor = cursor
	v.Cursor.X = min(m.width-1, v.Cursor.X+pad)
	v.Cursor.Y = min(m.height-1, v.Cursor.Y+offset)
	return v
}
