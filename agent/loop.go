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
	Messages []ai.Message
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
	emit(TurnStartEvent{})
	for _, prompt := range prompts {
		emit(MessageStartEvent{Message: prompt})
		emit(MessageEndEvent{Message: prompt})
	}
	for {
		reply, err := streamAssistantResponse(ctx, config.Provider, req, emit)
		req.Messages = append(req.Messages, reply)
		var results []ai.ToolResultMessage
		if err == nil && reply.StopReason != ai.StopLength {
			results, err = executeToolCalls(ctx, reply.ToolCalls(), tools, emit)
			for _, result := range results {
				req.Messages = append(req.Messages, result)
			}
		}
		emit(TurnEndEvent{Message: reply, ToolResults: results})
		err = cmp.Or(ctx.Err(), err)
		if err != nil || len(results) == 0 {
			messages := req.Messages[len(config.Messages):]
			emit(AgentEndEvent{Messages: messages})
			return messages, err
		}
		emit(TurnStartEvent{})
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

func executeToolCalls(ctx context.Context, calls []ai.ToolCall, tools map[string]Tool, emit func(Event)) ([]ai.ToolResultMessage, error) {
	var results []ai.ToolResultMessage
	for _, call := range calls {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		emit(ToolExecutionStartEvent{ToolCallID: call.ID, ToolName: call.Name, Args: call.Arguments})
		var result ToolResult
		err := ctx.Err()
		if tool := tools[call.Name]; tool == nil {
			result = toolFailure("Unknown tool: " + call.Name)
		} else if err == nil {
			result, err = tool.Execute(ctx, call, func(update ToolResult) {
				emit(ToolExecutionUpdateEvent{
					ToolCallID: call.ID, ToolName: call.Name,
					Args: call.Arguments, PartialResult: update,
				})
			})
		}
		if err != nil {
			emit(NewToolExecutionEndEvent(call, toolFailure(err.Error())))
			return results, err
		}
		emit(NewToolExecutionEndEvent(call, result))
		message := result.Message(call)
		results = append(results, message)
		emit(MessageStartEvent{Message: message})
		emit(MessageEndEvent{Message: message})
	}
	return results, nil
}

func toolFailure(text string) ToolResult {
	return ToolResult{IsError: true, Content: []ai.ToolResultContent{ai.TextContent{Text: text}}}
}
