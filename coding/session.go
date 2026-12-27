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

type AgentSession struct {
	agent     *agent.Agent
	session   *session.Session
	mu        sync.Mutex
	cancel    context.CancelFunc
	stopped   bool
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
	s := &AgentSession{session: config.Session, resources: loaded}
	if finish := config.Hooks.FinishTurn; finish != nil {
		config.Hooks.FinishTurn = func(ctx context.Context, turn agent.Turn) (agent.TurnDecision, error) {
			decision, err := finish(ctx, turn)
			s.stopped = decision == agent.TurnStop
			return decision, err
		}
	}
	s.agent = agent.New(agent.Config{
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
	if err := s.agent.ReplaceMessages(config.Session.Messages()); err != nil {
		return nil, err
	}
	s.agent.Subscribe(s.persist)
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

func (s *AgentSession) shouldContinue(ctx context.Context, reply ai.AssistantMessage, err error) bool {
	return err == nil && ctx.Err() == nil && s.writeErr == nil &&
		!s.stopped && reply.StopReason == ai.StopNormal && s.agent.HasQueuedMessages()
}

func (s *AgentSession) run(ctx context.Context, start func(context.Context) (ai.AssistantMessage, error)) (ai.AssistantMessage, error) {
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return ai.AssistantMessage{}, agent.ErrBusy
	}
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.writeErr = nil
	s.stopped = false
	s.mu.Unlock()
	defer cancel()

	reply, err := start(ctx)
	s.mu.Lock()
	for s.shouldContinue(ctx, reply, err) {
		s.mu.Unlock()
		next, nextErr := s.agent.Continue(ctx)
		s.mu.Lock()
		if nextErr == agent.ErrNoQueuedMessage && next.StopReason == "" {
			continue
		}
		if next.StopReason != "" {
			reply = next
		}
		err = nextErr
	}
	if s.writeErr != nil {
		err = errors.Join(s.writeErr, s.agent.ReplaceMessages(s.session.Messages()))
	} else if err == nil {
		err = ctx.Err()
	}
	s.cancel = nil
	s.mu.Unlock()
	return reply, err
}

func (s *AgentSession) Header() session.Header { return s.session.Header() }

func (s *AgentSession) Diagnostics() []resources.Diagnostic {
	return s.resources.Diagnostics()
}

type literalText struct{ ai.TextContent }

func LiteralText(text string) ai.UserContent { return literalText{ai.Text(text)} }

func (s *AgentSession) expand(content []ai.UserContent) []ai.UserContent {
	if len(content) == 0 {
		return content
	}
	block := content[0]
	copied := false
	replace := func(i int, text ai.TextContent) {
		if !copied {
			content = slices.Clone(content)
			copied = true
		}
		content[i] = text
	}
	for i, part := range content {
		if literal, ok := part.(literalText); ok {
			replace(i, literal.TextContent)
		}
	}
	if ptr, ok := block.(*ai.TextContent); ok && ptr != nil {
		block = *ptr
	}
	first, ok := block.(ai.TextContent)
	if !ok || first.TextSignature != "" || !strings.HasPrefix(first.Text, "/") {
		return content
	}
	text, err := s.resources.Expand(first.Text)
	if err == nil && text != first.Text {
		replace(0, ai.Text(text))
	}
	return content
}

func (s *AgentSession) Prompt(ctx context.Context, content ...ai.UserContent) (ai.AssistantMessage, error) {
	return s.run(ctx, func(ctx context.Context) (ai.AssistantMessage, error) {
		return s.agent.Prompt(ctx, s.expand(content)...)
	})
}

func (s *AgentSession) Continue(ctx context.Context) (ai.AssistantMessage, error) {
	return s.run(ctx, s.agent.Continue)
}

func (s *AgentSession) Abort() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *AgentSession) Steer(content ...ai.UserContent) {
	content = s.expand(content)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agent.Steer(content...)
}

func (s *AgentSession) FollowUp(content ...ai.UserContent) {
	content = s.expand(content)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agent.FollowUp(content...)
}

func (s *AgentSession) QueuedMessages() agent.QueuedMessages {
	return s.agent.QueuedMessages()
}

func (s *AgentSession) TakeQueuedMessages() agent.QueuedMessages {
	return s.agent.TakeQueuedMessages()
}

func (s *AgentSession) TakeQueuedText() ([]string, bool) {
	return s.agent.TakeQueuedText()
}

func (s *AgentSession) ClearQueues() { s.agent.ClearQueues() }

func (s *AgentSession) State() agent.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.agent.State()
	state.IsRunning = s.cancel != nil
	return state
}

func (s *AgentSession) Subscribe(listener func(Event)) func() {
	return s.agent.Subscribe(func(event agent.Event) { listener(event) })
}
