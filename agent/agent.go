package agent

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/argobell/tovi/ai"
)

var (
	ErrBusy            = errors.New("agent is already running")
	ErrNoQueuedMessage = errors.New("cannot continue from an assistant message without queued input")
)

type State struct {
	Messages         []ai.Message
	IsRunning        bool
	StreamingMessage *ai.AssistantMessage
	PendingToolCalls []string
	PendingSteering  int
	PendingFollowUp  int
	ErrorMessage     string
}

type Agent struct {
	mu        sync.Mutex
	config    Config
	state     State
	cancel    context.CancelFunc
	listeners []*subscription
	steering  []ai.Message
	followUp  []ai.Message
}

type subscription struct {
	notify func(Event)
}

func New(config Config) *Agent {
	config.Tools = slices.Clone(config.Tools)
	return &Agent{config: config}
}

func (a *Agent) State() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	state := a.state
	state.PendingSteering = len(a.steering)
	state.PendingFollowUp = len(a.followUp)
	state.Messages = slices.Clone(state.Messages)
	state.PendingToolCalls = slices.Clone(state.PendingToolCalls)
	if m := state.StreamingMessage; m != nil {
		reply := *m
		reply.Content = slices.Clone(m.Content)
		state.StreamingMessage = &reply
	}
	return state
}

func (a *Agent) Reset() error {
	return a.ReplaceMessages(nil)
}

func (a *Agent) ReplaceMessages(messages []ai.Message) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.IsRunning {
		return ErrBusy
	}
	a.state = State{Messages: slices.Clone(messages)}
	a.steering, a.followUp = nil, nil
	return nil
}

func (a *Agent) Steer(content ...ai.UserContent) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.steering = append(a.steering, ai.NewUserMessage(slices.Clone(content)...))
}

func (a *Agent) FollowUp(content ...ai.UserContent) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.followUp = append(a.followUp, ai.NewUserMessage(slices.Clone(content)...))
}

type QueuedMessages struct {
	Steering []ai.Message
	FollowUp []ai.Message
}

func (a *Agent) QueuedMessages() QueuedMessages {
	a.mu.Lock()
	defer a.mu.Unlock()
	return QueuedMessages{Steering: slices.Clone(a.steering), FollowUp: slices.Clone(a.followUp)}
}

func (a *Agent) TakeQueuedMessages() QueuedMessages {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := QueuedMessages{Steering: a.steering, FollowUp: a.followUp}
	a.steering, a.followUp = nil, nil
	return q
}

func (a *Agent) TakeQueuedText() ([]string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	parts := make([]string, 0, len(a.steering)+len(a.followUp))
	for _, queue := range [][]ai.Message{a.steering, a.followUp} {
		for _, msg := range queue {
			for _, block := range msg.(ai.UserMessage).Content {
				switch block.(type) {
				case ai.ImageContent, *ai.ImageContent:
					return nil, false
				}
			}
			parts = append(parts, msg.Text())
		}
	}
	a.steering, a.followUp = nil, nil
	return parts, true
}

func (a *Agent) ClearQueues() { a.TakeQueuedMessages() }

func (a *Agent) HasQueuedMessages() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.steering) > 0 || len(a.followUp) > 0
}

func (a *Agent) dequeue(queues ...*[]ai.Message) ai.Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, queue := range queues {
		if len(*queue) > 0 {
			message := (*queue)[0]
			(*queue)[0] = nil
			*queue = (*queue)[1:]
			return message
		}
	}
	return nil
}

func (a *Agent) Subscribe(listener func(Event)) func() {
	sub := &subscription{notify: listener}
	a.mu.Lock()
	a.listeners = append(slices.Clip(a.listeners), sub)
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if i := slices.Index(a.listeners, sub); i >= 0 {
			a.listeners = slices.Concat(a.listeners[:i], a.listeners[i+1:])
		}
	}
}

func (a *Agent) Abort() {
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *Agent) Prompt(ctx context.Context, content ...ai.UserContent) (ai.AssistantMessage, error) {
	return a.run(ctx, []ai.Message{ai.NewUserMessage(slices.Clone(content)...)})
}

func (a *Agent) Continue(ctx context.Context) (ai.AssistantMessage, error) {
	return a.run(ctx, nil)
}

func (a *Agent) queuedPrompt(ctx context.Context) (ai.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if msg := a.dequeue(&a.steering, &a.followUp); msg != nil {
		return msg, nil
	}
	return nil, ErrNoQueuedMessage
}

func (a *Agent) start(cancel context.CancelFunc, prompts []ai.Message) (LoopConfig, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.IsRunning {
		return LoopConfig{}, ErrBusy
	}
	history := a.state.Messages
	config := LoopConfig{
		Config:             a.config,
		Messages:           history,
		GetSteeringMessage: func() ai.Message { return a.dequeue(&a.steering) },
		GetFollowUpMessage: func() ai.Message { return a.dequeue(&a.followUp) },
	}
	if len(prompts) == 0 {
		if len(history) == 0 {
			return LoopConfig{}, errors.New("no messages to continue from")
		}
		switch history[len(history)-1].(type) {
		case ai.UserMessage, *ai.UserMessage, ai.ToolResultMessage, *ai.ToolResultMessage:
		case ai.AssistantMessage, *ai.AssistantMessage:
			if len(a.steering) == 0 && len(a.followUp) == 0 {
				return LoopConfig{}, ErrNoQueuedMessage
			}
			config.initialMessage = a.queuedPrompt
		default:
			return LoopConfig{}, errors.New("continue requires a user message or tool result")
		}
	}
	a.state.IsRunning = true
	a.state.ErrorMessage = ""
	a.cancel = cancel
	return config, nil
}

func (a *Agent) run(ctx context.Context, prompts []ai.Message) (reply ai.AssistantMessage, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	config, err := a.start(cancel, prompts)
	if err != nil {
		return reply, err
	}
	defer func() {
		var message string
		if err != nil && !(err == ErrNoQueuedMessage && reply.StopReason == "") {
			message = err.Error()
		}
		a.mu.Lock()
		a.state = State{Messages: a.state.Messages, ErrorMessage: message}
		a.cancel = nil
		a.mu.Unlock()
	}()
	messages, err := RunLoop(ctx, config, prompts, a.emit)
	for _, msg := range slices.Backward(messages) {
		if m, ok := msg.(ai.AssistantMessage); ok {
			return m, err
		}
	}
	return reply, err
}

func (a *Agent) emit(event Event) {
	a.mu.Lock()
	switch e := event.(type) {
	case MessageStartEvent:
		switch m := e.Message.(type) {
		case *ai.AssistantMessage:
			a.updateStream(m)
		case ai.AssistantMessage:
			a.updateStream(&m)
		}
	case MessageUpdateEvent:
		a.updateStream(e.Message)
	case MessageEndEvent:
		a.state.StreamingMessage = nil
		a.state.Messages = append(a.state.Messages, e.Message)
	case ToolExecutionStartEvent:
		a.state.PendingToolCalls = []string{e.ToolCallID}
	case ToolExecutionEndEvent:
		a.state.PendingToolCalls = nil
	case TurnEndEvent:
		a.state.ErrorMessage = e.Message.(ai.AssistantMessage).ErrorMessage
	}
	listeners := a.listeners
	a.mu.Unlock()
	for _, sub := range listeners {
		sub.notify(event)
	}
}

func (a *Agent) updateStream(m *ai.AssistantMessage) {
	if m == nil {
		return
	}
	if a.state.StreamingMessage == nil {
		a.state.StreamingMessage = new(ai.AssistantMessage)
	}
	reply := a.state.StreamingMessage
	content := append(reply.Content[:0], m.Content...)
	*reply = *m
	reply.Content = content
	if m.Usage != nil {
		reply.Usage = new(*m.Usage)
	}
	for i, block := range content {
		switch b := block.(type) {
		case *ai.TextContent:
			content[i] = *b
		case *ai.ThinkingContent:
			content[i] = *b
		case *ai.ToolCall:
			content[i] = copyCall(*b)
		case ai.ToolCall:
			content[i] = copyCall(b)
		}
	}
}

func copyCall(call ai.ToolCall) ai.ToolCall {
	call.Arguments = slices.Clone(call.Arguments)
	return call
}
