package ai

import (
	"context"
	"errors"
	"iter"
)

type Provider interface {
	Stream(context.Context, Request) iter.Seq2[StreamEvent, error]
}

type Request struct {
	Model    Model
	System   string
	Messages []Message
	Tools    []Tool
}

func transformMessages(history []Message) ([]Message, error) {
	messages := make([]Message, 0, len(history))
	var calls []ToolCall
	answered := make(map[string]bool)
	flush := func() {
		for _, call := range calls {
			if !answered[call.ID] {
				result := NewToolResultMessage(call.ID, call.Name, Text("No result provided"))
				result.IsError = true
				messages = append(messages, result)
			}
		}
		calls = nil
		clear(answered)
	}
	for _, msg := range history {
		if result, ok := valueAs[ToolResultMessage](msg); ok {
			answered[result.ToolCallID] = true
			messages = append(messages, msg)
			continue
		}
		flush()
		if reply, ok := valueAs[AssistantMessage](msg); ok {
			switch reply.StopReason {
			case StopError, StopAborted:
				continue
			case StopPending:
				return nil, errors.New("cannot send a pending assistant message")
			}
			if err := reply.validate(); err != nil {
				return nil, err
			}
			calls = reply.ToolCalls()
		}
		messages = append(messages, msg)
	}
	flush()
	return messages, nil
}
