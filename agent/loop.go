package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/argobell/tovi/ai"
)

type Config struct {
	Provider ai.Provider
	Model    ai.Model
	System   string
	Tools    []Tool
	Hooks    Hooks
}

type Hooks struct {
	BeforeToolCall func(context.Context, ai.ToolCall) error
	AfterToolCall  func(context.Context, ai.ToolCall, ToolResult) (ToolResult, error)
	FinishTurn     func(context.Context, Turn) (TurnDecision, error)
}

type Turn struct {
	Message     ai.AssistantMessage
	ToolResults []ai.ToolResultMessage
	Messages    []ai.Message
	NewMessages []ai.Message
}

type TurnDecision uint8

const (
	TurnDefault TurnDecision = iota
	TurnStop
	TurnContinue
)

type LoopConfig struct {
	Config
	Messages           []ai.Message
	GetSteeringMessage func() ai.Message
	GetFollowUpMessage func() ai.Message
	initialMessage     func(context.Context) (ai.Message, error)
}

func (c LoopConfig) nextMessage(allowFollowUp bool) ai.Message {
	if c.GetSteeringMessage != nil {
		if msg := c.GetSteeringMessage(); msg != nil {
			return msg
		}
	}
	if allowFollowUp && c.GetFollowUpMessage != nil {
		return c.GetFollowUpMessage()
	}
	return nil
}

func RunLoop(ctx context.Context, config LoopConfig, prompts []ai.Message, emit func(Event)) ([]ai.Message, error) {
	if emit == nil {
		emit = func(Event) {}
	}
	req := ai.Request{
		Model:    config.Model,
		System:   config.System,
		Messages: slices.Concat(config.Messages, prompts),
	}
	tools := make(map[string]Tool, len(config.Tools))
	for _, tool := range config.Tools {
		def := tool.Definition()
		if _, exists := tools[def.Name]; exists {
			return nil, fmt.Errorf("duplicate tool %q", def.Name)
		}
		tools[def.Name] = tool
		req.Tools = append(req.Tools, def)
	}

	emit(AgentStartEvent{})
	var next ai.Message
	if config.initialMessage != nil {
		var err error
		next, err = config.initialMessage(ctx)
		if err != nil {
			emit(AgentEndEvent{})
			return nil, err
		}
	}
	emit(TurnStartEvent{})
	for _, prompt := range prompts {
		emit(MessageStartEvent{Message: prompt})
		emit(MessageEndEvent{Message: prompt})
	}
	if next == nil && ctx.Err() == nil {
		next = config.nextMessage(false)
	}
	for {
		if next != nil {
			req.Messages = append(req.Messages, next)
			emit(MessageStartEvent{Message: next})
			emit(MessageEndEvent{Message: next})
		}
		reply, err := streamAssistantResponse(ctx, config.Provider, req, emit)
		req.Messages = append(req.Messages, reply)
		var results []ai.ToolResultMessage
		if err == nil {
			results, err = executeToolCalls(ctx, reply, tools, config.Hooks, emit)
			for _, result := range results {
				req.Messages = append(req.Messages, result)
			}
		}
		messages := req.Messages[len(config.Messages):]
		var decision TurnDecision
		var hookErr error
		if finish := config.Hooks.FinishTurn; finish != nil {
			err = cmp.Or(err, ctx.Err())
			decision, hookErr = finish(ctx, Turn{
				Message: reply, ToolResults: results,
				Messages: req.Messages, NewMessages: messages,
			})
		}
		emit(TurnEndEvent{Message: reply, ToolResults: results})
		err = cmp.Or(err, hookErr, ctx.Err())
		if err == nil && reply.StopReason != ai.StopLength && decision != TurnStop {
			next = config.nextMessage(len(results) == 0)
			if next != nil || len(results) > 0 || decision == TurnContinue {
				emit(TurnStartEvent{})
				continue
			}
		}
		emit(AgentEndEvent{Messages: messages})
		return messages, err
	}
}

func streamAssistantResponse(ctx context.Context, provider ai.Provider, req ai.Request, emit func(Event)) (ai.AssistantMessage, error) {
	var partial *ai.AssistantMessage
	var reply ai.AssistantMessage
	err := ctx.Err()
	if err == nil {
		err = io.ErrUnexpectedEOF
	stream:
		for event, streamErr := range provider.Stream(ctx, req) {
			if streamErr != nil {
				err = streamErr
				break
			}
			switch e := event.(type) {
			case ai.Start:
				partial = e.Partial
				emit(MessageStartEvent{Message: partial})
			case ai.Done:
				reply, err = e.Message, nil
				break stream
			default:
				emit(MessageUpdateEvent{Message: partial, Event: event})
			}
		}
	}
	if err != nil {
		if partial != nil {
			reply = *partial
		} else {
			reply = ai.NewAssistantMessage()
			reply.Model, reply.Provider = req.Model.ID, req.Model.Provider
		}
		reply.StopReason, reply.ErrorMessage = ai.StopError, err.Error()
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			reply.StopReason = ai.StopAborted
		}
	}
	if partial == nil {
		emit(MessageStartEvent{Message: reply})
	}
	emit(MessageEndEvent{Message: reply})
	return reply, err
}

func executeToolCalls(ctx context.Context, reply ai.AssistantMessage, tools map[string]Tool, hooks Hooks, emit func(Event)) ([]ai.ToolResultMessage, error) {
	var results []ai.ToolResultMessage
	var err error
	for _, call := range reply.ToolCalls() {
		err = cmp.Or(err, ctx.Err())
		var result ToolResult
		switch {
		case reply.StopReason == ai.StopLength:
			result = toolFailure("Tool call skipped: response truncated")
		case err != nil:
			result = toolFailure("Tool call skipped: " + err.Error())
		default:
			emit(ToolExecutionStartEvent{ToolCallID: call.ID, ToolName: call.Name, Args: call.Arguments})
			result, err = executeToolCall(ctx, call, tools[call.Name], hooks, emit)
			if err != nil {
				result = toolFailure(err.Error())
			}
			emit(NewToolExecutionEndEvent(call, result))
		}
		message := result.Message(call)
		results = append(results, message)
		emit(MessageStartEvent{Message: message})
		emit(MessageEndEvent{Message: message})
	}
	return results, err
}

func executeToolCall(ctx context.Context, call ai.ToolCall, tool Tool, hooks Hooks, emit func(Event)) (ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return ToolResult{}, err
	}
	if tool == nil {
		return toolFailure("Unknown tool: " + call.Name), nil
	}
	if hooks.BeforeToolCall != nil {
		if err := hooks.BeforeToolCall(ctx, call); err != nil {
			return toolFailure(err.Error()), nil
		}
		if err := ctx.Err(); err != nil {
			return ToolResult{}, err
		}
	}
	result, err := tool.Execute(ctx, call, func(update ToolResult) {
		emit(ToolExecutionUpdateEvent{
			ToolCallID: call.ID, ToolName: call.Name,
			Args: call.Arguments, PartialResult: update,
		})
	})
	if err != nil || hooks.AfterToolCall == nil {
		return result, err
	}
	result, err = hooks.AfterToolCall(ctx, call, result)
	if err != nil {
		return toolFailure(err.Error()), nil
	}
	return result, nil
}

func toolFailure(text string) ToolResult {
	return ToolResult{IsError: true, Content: []ai.ToolResultContent{ai.Text(text)}}
}
