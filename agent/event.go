// Package agent defines portable tool and event contracts.
package agent

import (
	"encoding/json/jsontext"

	"github.com/argobell/tovi/ai"
)

// Event describes one step in a run.
type Event interface {
	event()
	Type() EventType
}

type EventType string

const (
	AgentStart          EventType = "agent_start"
	AgentEnd            EventType = "agent_end"
	TurnStart           EventType = "turn_start"
	TurnEnd             EventType = "turn_end"
	MessageStart        EventType = "message_start"
	MessageUpdate       EventType = "message_update"
	MessageEnd          EventType = "message_end"
	ToolExecutionStart  EventType = "tool_execution_start"
	ToolExecutionUpdate EventType = "tool_execution_update"
	ToolExecutionEnd    EventType = "tool_execution_end"
)

type AgentStartEvent struct{}

func (AgentStartEvent) event()          {}
func (AgentStartEvent) Type() EventType { return AgentStart }

type AgentEndEvent struct {
	Messages []ai.Message `json:"messages"`
}

func (AgentEndEvent) event()          {}
func (AgentEndEvent) Type() EventType { return AgentEnd }

type TurnStartEvent struct{}

func (TurnStartEvent) event()          {}
func (TurnStartEvent) Type() EventType { return TurnStart }

type TurnEndEvent struct {
	Message     ai.Message             `json:"message"`
	ToolResults []ai.ToolResultMessage `json:"toolResults"`
}

func (TurnEndEvent) event()          {}
func (TurnEndEvent) Type() EventType { return TurnEnd }

type messageFields struct {
	Message ai.Message `json:"message"`
}

type MessageStartEvent messageFields

func (MessageStartEvent) event()          {}
func (MessageStartEvent) Type() EventType { return MessageStart }

// MessageUpdateEvent pairs a live assistant message with the update that changed it.
// Event is nil for older records that contain only a message.
type MessageUpdateEvent struct {
	Message *ai.AssistantMessage
	Event   ai.StreamEvent
}

func (MessageUpdateEvent) event()          {}
func (MessageUpdateEvent) Type() EventType { return MessageUpdate }

type MessageEndEvent messageFields

func (MessageEndEvent) event()          {}
func (MessageEndEvent) Type() EventType { return MessageEnd }

type ToolExecutionStartEvent struct {
	ToolCallID string         `json:"toolCallId"`
	ToolName   string         `json:"toolName"`
	Args       jsontext.Value `json:"args"`
}

func (ToolExecutionStartEvent) event()          {}
func (ToolExecutionStartEvent) Type() EventType { return ToolExecutionStart }

type ToolExecutionUpdateEvent struct {
	ToolCallID    string         `json:"toolCallId"`
	ToolName      string         `json:"toolName"`
	Args          jsontext.Value `json:"args"`
	PartialResult ToolResult     `json:"partialResult"`
}

func (ToolExecutionUpdateEvent) event()          {}
func (ToolExecutionUpdateEvent) Type() EventType { return ToolExecutionUpdate }

type ToolExecutionEndEvent struct {
	ToolCallID string     `json:"toolCallId"`
	ToolName   string     `json:"toolName"`
	Result     ToolResult `json:"result"`
}

// NewToolExecutionEndEvent associates a final result with its call.
func NewToolExecutionEndEvent(call ai.ToolCall, result ToolResult) ToolExecutionEndEvent {
	return ToolExecutionEndEvent{ToolCallID: call.ID, ToolName: call.Name, Result: result}
}

func (ToolExecutionEndEvent) event()          {}
func (ToolExecutionEndEvent) Type() EventType { return ToolExecutionEnd }
