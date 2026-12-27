package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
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
	quitting, stopping  bool
	help, windowsKeys   bool
	pending             int
	previews            [4]string
	helpOffset          int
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
	m.windowsKeys = runtime.GOOS == "windows" || os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != ""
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
		start = m.submit(false)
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

func (m *model) submit(followUp bool) tea.Cmd {
	if m.stopping {
		m.notice = "Waiting for interruption"
		return nil
	}
	if m.editor.Length() == 0 {
		if followUp || m.cancel != nil {
			return nil
		}
		m.refreshQueue()
		if m.pending == 0 {
			return nil
		}
		if len(m.transcript.entries) == 0 {
			m.notice = "Send a first prompt before continuing"
			return nil
		}
		return m.start("", nil)
	}
	literals := m.editor.literals
	text := m.editor.submit()
	if text == "" {
		return nil
	}
	var content ai.UserContent = ai.Text(text)
	if slices.Contains(literals, slashCommand(text)) {
		content = coding.LiteralText(text)
	}
	switch {
	case followUp:
		m.session.FollowUp(content)
	case m.cancel != nil:
		m.session.Steer(content)
	default:
		return m.start(text, content)
	}
	m.refreshQueue()
	return nil
}

func (m *model) restore() {
	if parts, ok := m.session.TakeQueuedText(); ok {
		m.editor.restore(parts)
	} else {
		m.notice = "Cannot restore messages with images. Queue unchanged."
	}
	m.refreshQueue()
}

func (m *model) start(prompt string, content ai.UserContent) tea.Cmd {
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
		var reply ai.AssistantMessage
		var err error
		if content == nil {
			reply, err = m.session.Continue(ctx)
		} else {
			reply, err = m.session.Prompt(ctx, content)
		}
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
		m.help = false
		m.lastClear = time.Time{}
		m.notice = m.editor.update(msg)
	case tea.ClipboardMsg:
		return m.Update(tea.PasteMsg{Content: msg.Content})
	case tea.MouseClickMsg:
		if !m.help {
			m.click(msg)
		}
	case tea.MouseWheelMsg:
		if !m.help {
			m.scroll(msg)
		} else if msg.Button == tea.MouseWheelDown {
			m.scrollHelp(3)
		} else if msg.Button == tea.MouseWheelUp {
			m.scrollHelp(-3)
		}
	case preview:
		m.show(msg.entry)
	case entry:
		if msg.role == ai.User {
			m.refreshQueue()
		}
		m.add(msg)
	case spinner.TickMsg:
		if m.cancel != nil {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
	case doneMsg:
		m.cancel = nil
		m.stopping = false
		m.refreshQueue()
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
	key := k.String()
	if m.windowsKeys {
		switch key {
		case "ctrl+q":
			key = "alt+enter"
		case "alt+q":
			key = "alt+up"
		}
	}
	if key == "ctrl+/" || key == "ctrl+_" {
		m.help = !m.help
		m.helpOffset = 0
		m.lastClear = time.Time{}
		return nil
	}
	if m.help {
		switch key {
		case "up":
			m.scrollHelp(-1)
		case "down":
			m.scrollHelp(1)
		case "pgup":
			m.scrollHelp(-max(1, m.height-2))
		case "pgdown":
			m.scrollHelp(max(1, m.height-2))
		case "esc", "enter":
			m.help = false
		}
		return nil
	}
	if key == "ctrl+c" {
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
	switch key {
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
		if m.cancel == nil && m.editor.Length() == 0 {
			return tea.Quit
		}
	case "esc":
		if m.cancel != nil {
			m.stopping = true
			m.cancel()
			m.refreshQueue()
		}
		return nil
	case "enter", "ctrl+m":
		return m.submit(false)
	case "alt+enter":
		return m.submit(true)
	case "alt+up":
		m.restore()
		return nil
	case "ctrl+u":
		if m.editor.Length() == 0 {
			m.session.ClearQueues()
			m.refreshQueue()
			return nil
		}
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
		if m.pending > 0 {
			m.refreshQueue()
		}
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

type layout struct {
	height, footer, queued int
	rules, running         bool
}

func (m *model) layout() layout {
	height := m.height - m.editor.Height()
	footer := min(2, height)
	height -= footer
	rules := height >= 2
	if rules {
		height -= 2
	}
	queued := min(len(m.previews), m.pending, max(0, height-1))
	height -= queued
	running := m.cancel != nil && height > 0
	if running && m.transcript.live.tool != nil {
		top := m.transcript.top(height)
		running = m.transcript.base < top || m.transcript.base >= top+height
	}
	if running {
		height--
	}
	return layout{height, footer, queued, rules, running}
}

func (m *model) View() tea.View {
	v := tea.View{AltScreen: true, MouseMode: tea.MouseModeCellMotion}
	if m.width == 0 {
		return v
	}
	s := m.styles
	pad := m.padding()
	w := m.width - 2*pad
	if m.help {
		v.Content = m.helpView()
		return v
	}
	l := m.layout()
	h := l.height
	var rule string
	if l.rules {
		rule = s.rule.Render(strings.Repeat(s.line, w))
	}
	lines := make([]string, h, m.height)
	rows := m.transcript.rows
	top := m.transcript.top(h)
	copy(lines, rows[top:])
	if e := m.transcript.live; e.tool != nil && m.transcript.base >= top && m.transcript.base < top+h {
		lines[m.transcript.base-top], _ = m.toolHeader(e)
	}
	if l.running {
		label, start := "Working", m.started
		if t := m.transcript.live.tool; t != nil {
			label, start = t.label(), t.started
		}
		activity := fmt.Sprintf("%s %s  %ds", s.prompt.Render(m.spinner.View()), label, int(time.Since(start).Seconds()))
		lines = append(lines, activity)
	}
	lines = m.appendQueue(lines, l.queued)
	if rule != "" {
		lines = append(lines, rule)
	}
	offset := len(lines)
	input, cursor := m.editor.render()
	lines = append(lines, input...)
	if rule != "" {
		lines = append(lines, rule)
	}
	if l.footer > 0 {
		lines = append(lines, m.status(w))
	}
	if l.footer == 2 {
		hint := m.hint(w)
		lines = append(lines, s.muted.Render(cmp.Or(m.notice, hint)))
	}
	margin := strings.Repeat(" ", pad)
	for i, line := range lines {
		if len(line) > w {
			lines[i] = ansi.Truncate(line, w, "")
		}
	}
	lines[0] = margin + lines[0]
	v.Content = strings.Join(lines, "\n"+margin)
	v.Cursor = cursor
	v.Cursor.X = min(m.width-1, v.Cursor.X+pad)
	v.Cursor.Y = min(m.height-1, v.Cursor.Y+offset)
	return v
}
