package coding

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
)

type Event interface {
	Type() agent.EventType
}

func deref(v any) any {
	p := reflect.Indirect(reflect.ValueOf(v))
	if !p.IsValid() {
		return nil
	}
	return p.Interface()
}

func MarshalEvent(event Event) ([]byte, error) {
	switch e := deref(event).(type) {
	case agent.AgentStartEvent, agent.TurnStartEvent, agent.MessageEndEvent, agent.ToolExecutionStartEvent:
		return json.Marshal(e)
	case agent.MessageStartEvent:
		msg, ok := deref(e.Message).(ai.Message)
		if !ok {
			return nil, errors.New("missing start message")
		}
		result, _ := msg.(ai.ToolResultMessage)
		return json.Marshal(struct {
			Type       agent.EventType `json:"type"`
			Role       ai.Role         `json:"role"`
			ToolCallID string          `json:"toolCallId,omitzero"`
		}{e.Type(), msg.Role(), result.ToolCallID})
	case agent.MessageUpdateEvent:
		return e.MarshalDelta()
	case agent.ToolExecutionUpdateEvent:
		return json.Marshal(struct {
			Type          agent.EventType  `json:"type"`
			ToolCallID    string           `json:"toolCallId"`
			ToolName      string           `json:"toolName"`
			PartialResult agent.ToolResult `json:"partialResult"`
		}{e.Type(), e.ToolCallID, e.ToolName, e.PartialResult})
	case agent.ToolExecutionEndEvent:
		return json.Marshal(struct {
			Type       agent.EventType `json:"type"`
			ToolCallID string          `json:"toolCallId"`
			ToolName   string          `json:"toolName"`
			IsError    bool            `json:"isError"`
		}{e.Type(), e.ToolCallID, e.ToolName, e.Result.IsError})
	case agent.TurnEndEvent:
		reply, ok := deref(e.Message).(ai.AssistantMessage)
		if !ok {
			return nil, errors.New("missing turn assistant message")
		}
		return json.Marshal(struct {
			Type       agent.EventType `json:"type"`
			StopReason ai.StopReason   `json:"stopReason"`
		}{e.Type(), reply.StopReason})
	case agent.AgentEndEvent:
		return json.Marshal(struct {
			Type agent.EventType `json:"type"`
		}{e.Type()})
	default:
		return nil, fmt.Errorf("unsupported JSONL event %T", event)
	}
}
