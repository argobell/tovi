package tui

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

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
	unsubscribe := session.Subscribe(m.event)
	_, err := p.Run()
	cancel()
	m.work.Wait()
	unsubscribe()
	if err != nil {
		return err
	}
	if text := m.transcript.plain(); text != "" {
		_, err = io.WriteString(out, text)
	}
	return err
}

type model struct {
	ctx                       context.Context
	session                   *coding.AgentSession
	opts                      Options
	send                      func(tea.Msg)
	work                      sync.WaitGroup
	cancel                    context.CancelFunc
	started, lastClear        time.Time
	quitting                  bool
	spinner                   spinner.Model
	tool, notice, branch, cwd string
	width, height             int
	editor                    editor
	transcript                transcript
	styles                    styles
}

type clearMsg time.Time
type branchMsg string
type toolMsg string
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
	m.setStyles(true)
	return m
}

func (m *model) Init() tea.Cmd {
	var start tea.Cmd
	if strings.TrimSpace(m.opts.Prompt) != "" {
		m.editor.update(tea.PasteMsg{Content: m.opts.Prompt})
		start = m.start(m.editor.submit())
	}
	return tea.Batch(tea.RequestBackgroundColor, m.gitBranch, start)
}

func (m *model) gitBranch() tea.Msg {
	cmd := exec.CommandContext(m.ctx, "git", "branch", "--show-current")
	cmd.Dir = m.session.Header().CWD
	out, _ := cmd.Output()
	return branchMsg(strings.TrimSpace(string(out)))
}

func (m *model) event(event coding.Event) {
	switch ev := event.(type) {
	case agent.ToolExecutionStartEvent:
		m.send(toolMsg(ev.ToolName))
	case agent.MessageEndEvent:
		switch msg := ev.Message.(type) {
		case ai.AssistantMessage:
			if text := msg.Text(); text != "" {
				m.send(entry{ai.Assistant, text})
			}
		case ai.ToolResultMessage:
			m.send(entry{ai.ToolResult, msg.ToolName})
		}
	}
}

func (m *model) start(prompt string) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	m.started = time.Now()
	m.add(entry{ai.User, prompt})
	animation := spinner.MiniDot
	if m.styles.ascii {
		animation = spinner.Line
	}
	m.spinner = spinner.New(spinner.WithSpinner(animation))
	m.work.Go(func() {
		defer cancel()
		reply, err := m.session.Prompt(ctx, ai.Text(prompt))
		m.send(doneMsg{err, reply.StopReason})
	})
	return m.spinner.Tick
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
	case tea.BackgroundColorMsg:
		m.setStyles(msg.IsDark())
	case branchMsg:
		m.branch = string(msg)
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
	case entry:
		m.tool = ""
		m.add(msg)
	case toolMsg:
		m.tool = string(msg)
	case spinner.TickMsg:
		if m.cancel != nil {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
	case doneMsg:
		m.cancel = nil
		m.tool = ""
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
		return m, m.gitBranch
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
	case "ctrl+v":
		return tea.ReadClipboard
	}
	m.notice = m.editor.update(k)
	return nil
}
