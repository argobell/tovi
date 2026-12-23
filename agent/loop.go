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
}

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
			results, err = executeToolCalls(ctx, reply, tools, emit)
			for _, result := range results {
				req.Messages = append(req.Messages, result)
			}
		}
		emit(TurnEndEvent{Message: reply, ToolResults: results})
		err = cmp.Or(err, ctx.Err())
		if err == nil && reply.StopReason != ai.StopLength {
			next = config.nextMessage(len(results) == 0)
			if next != nil || len(results) > 0 {
				emit(TurnStartEvent{})
				continue
			}
		}
		messages := req.Messages[len(config.Messages):]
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

func executeToolCalls(ctx context.Context, reply ai.AssistantMessage, tools map[string]Tool, emit func(Event)) ([]ai.ToolResultMessage, error) {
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
			result, err = executeToolCall(ctx, call, tools[call.Name], emit)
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

func executeToolCall(ctx context.Context, call ai.ToolCall, tool Tool, emit func(Event)) (ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return ToolResult{}, err
	}
	if tool == nil {
		return toolFailure("Unknown tool: " + call.Name), nil
	}
	return tool.Execute(ctx, call, func(update ToolResult) {
		emit(ToolExecutionUpdateEvent{
			ToolCallID: call.ID, ToolName: call.Name,
			Args: call.Arguments, PartialResult: update,
		})
	})
}

func toolFailure(text string) ToolResult {
	return ToolResult{IsError: true, Content: []ai.ToolResultContent{ai.Text(text)}}
}
