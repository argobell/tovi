package coding

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding/resources"
	"github.com/argobell/tovi/coding/session"
	"github.com/argobell/tovi/coding/tools"
)

type Config struct {
	Provider ai.Provider
	Model    ai.Model
	System   string
	Tools    []agent.Tool
	Hooks    agent.Hooks

	CWD     string
	Session *session.Session

	SkillsDir  string
	PromptsDir string

	ProjectInstructions []ProjectInstruction
}

type Event interface {
	Type() agent.EventType
}

type AgentSession struct {
	agent     *agent.Agent
	session   *session.Session
	runMu     sync.Mutex
	writeErr  error
	resources *resources.Resources
}

func NewAgentSession(config Config) (*AgentSession, error) {
	if config.Provider == nil {
		return nil, errors.New("missing provider")
	}
	if strings.TrimSpace(config.Model.ID) == "" {
		return nil, errors.New("missing model ID")
	}
	if config.CWD == "" && config.Session != nil {
		config.CWD = config.Session.Header().CWD
	}
	cwd, err := filepath.Abs(config.CWD)
	if err != nil {
		return nil, err
	}
	if config.Session == nil {
		config.Session = session.New(cwd)
	}
	if config.Tools == nil {
		config.Tools = tools.Default(cwd)
	}
	loaded := resources.Load(resources.Config{
		CWD:        cwd,
		SkillsDir:  config.SkillsDir,
		PromptsDir: config.PromptsDir,
	})
	a := agent.New(agent.Config{
		Provider: config.Provider,
		Model:    config.Model,
		System: BuildSystemPrompt(PromptInput{
			Preamble:            config.System,
			Tools:               toolPrompts(config.Tools),
			ProjectInstructions: config.ProjectInstructions,
			Skills:              loaded.Skills(),
			CWD:                 cwd,
		}),
		Tools: config.Tools,
		Hooks: config.Hooks,
	})
	if err := a.ReplaceMessages(config.Session.Messages()); err != nil {
		return nil, err
	}
	s := &AgentSession{
		agent:     a,
		session:   config.Session,
		resources: loaded,
	}
	a.Subscribe(s.persist)
	return s, nil
}

func (s *AgentSession) persist(event agent.Event) {
	end, ok := event.(agent.MessageEndEvent)
	if !ok || s.writeErr != nil {
		return
	}
	if _, err := s.session.AppendMessage(end.Message); err != nil {
		s.writeErr = err
		s.agent.Abort()
	}
}

func (s *AgentSession) run(start func() (ai.AssistantMessage, error)) (ai.AssistantMessage, error) {
	if !s.runMu.TryLock() {
		return ai.AssistantMessage{}, agent.ErrBusy
	}
	defer s.runMu.Unlock()
	s.writeErr = nil
	reply, err := start()
	if s.writeErr != nil {
		return reply, errors.Join(s.writeErr, s.agent.ReplaceMessages(s.session.Messages()))
	}
	return reply, err
}

func (s *AgentSession) Header() session.Header { return s.session.Header() }

func (s *AgentSession) Diagnostics() []resources.Diagnostic {
	return s.resources.Diagnostics()
}

func (s *AgentSession) expand(content []ai.UserContent) []ai.UserContent {
	if len(content) == 0 {
		return content
	}
	block := content[0]
	if ptr, ok := block.(*ai.TextContent); ok && ptr != nil {
		block = *ptr
	}
	first, ok := block.(ai.TextContent)
	if !ok || first.TextSignature != "" || !strings.HasPrefix(first.Text, "/") {
		return content
	}
	text, err := s.resources.Expand(first.Text)
	if err != nil || text == first.Text {
		return content
	}
	out := slices.Clone(content)
	out[0] = ai.Text(text)
	return out
}

func (s *AgentSession) Prompt(ctx context.Context, content ...ai.UserContent) (ai.AssistantMessage, error) {
	return s.run(func() (ai.AssistantMessage, error) { return s.agent.Prompt(ctx, s.expand(content)...) })
}

func (s *AgentSession) Continue(ctx context.Context) (ai.AssistantMessage, error) {
	return s.run(func() (ai.AssistantMessage, error) { return s.agent.Continue(ctx) })
}

func (s *AgentSession) Abort()                             { s.agent.Abort() }
func (s *AgentSession) Steer(content ...ai.UserContent)    { s.agent.Steer(s.expand(content)...) }
func (s *AgentSession) FollowUp(content ...ai.UserContent) { s.agent.FollowUp(s.expand(content)...) }
func (s *AgentSession) ClearQueues()                       { s.agent.ClearQueues() }
func (s *AgentSession) State() agent.State                 { return s.agent.State() }

func (s *AgentSession) Subscribe(listener func(Event)) func() {
	return s.agent.Subscribe(func(event agent.Event) { listener(event) })
}
