package ai

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Role string

const (
	User       Role = "user"
	Assistant  Role = "assistant"
	ToolResult Role = "toolResult"
)

type StopReason string

const (
	StopPending StopReason = "pending"
	StopNormal  StopReason = "stop"
	StopLength  StopReason = "length"
	StopToolUse StopReason = "toolUse"
	StopError   StopReason = "error"
	StopAborted StopReason = "aborted"
)

func (r StopReason) complete() bool {
	return r == StopNormal || r == StopLength || r == StopToolUse
}

// Message is one entry in a transcript. Timestamps are Unix milliseconds.
type Message interface {
	message()
	Role() Role
	Text() string
}

type UserMessage struct {
	Content   Blocks[UserContent] `json:"content"`
	Timestamp int64               `json:"timestamp"`
}

type AssistantMessage struct {
	Model        string                   `json:"model,omitzero"`
	Provider     string                   `json:"provider,omitzero"`
	Usage        *Usage                   `json:"usage,omitzero"`
	Content      Blocks[AssistantContent] `json:"content"`
	StopReason   StopReason               `json:"stopReason"`
	ErrorMessage string                   `json:"errorMessage,omitempty"`
	Timestamp    int64                    `json:"timestamp"`
}

type ToolResultMessage struct {
	ToolCallID string                    `json:"toolCallId"`
	ToolName   string                    `json:"toolName"`
	Content    Blocks[ToolResultContent] `json:"content"`
	Details    jsontext.Value            `json:"details,omitzero"`
	IsError    bool                      `json:"isError"`
	Timestamp  int64                     `json:"timestamp"`
}

func NewUserMessage(content ...UserContent) UserMessage {
	return UserMessage{Content: content, Timestamp: time.Now().UnixMilli()}
}
func NewAssistantMessage(content ...AssistantContent) AssistantMessage {
	return AssistantMessage{Content: content, StopReason: StopNormal, Timestamp: time.Now().UnixMilli()}
}
func NewToolResultMessage(id, name string, content ...ToolResultContent) ToolResultMessage {
	return ToolResultMessage{ToolCallID: id, ToolName: name, Content: content, Timestamp: time.Now().UnixMilli()}
}

func (UserMessage) message()         {}
func (AssistantMessage) message()    {}
func (ToolResultMessage) message()   {}
func (UserMessage) Role() Role       { return User }
func (AssistantMessage) Role() Role  { return Assistant }
func (ToolResultMessage) Role() Role { return ToolResult }

func (m UserMessage) Text() string       { return text(m.Content) }
func (m AssistantMessage) Text() string  { return text(m.Content) }
func (m ToolResultMessage) Text() string { return text(m.Content) }

// Messages and content blocks may be supplied by value or by pointer.
func valueAs[T any](block any) (T, bool) {
	if ptr, ok := block.(*T); ok && ptr != nil {
		return *ptr, true
	}
	v, ok := block.(T)
	return v, ok
}

func text[T Content](blocks []T) string {
	var b strings.Builder
	for _, block := range blocks {
		if v, ok := valueAs[TextContent](block); ok {
			b.WriteString(v.Text)
		}
	}
	return b.String()
}

func (m AssistantMessage) ThinkingText() string {
	var b strings.Builder
	for _, block := range m.Content {
		if v, ok := valueAs[ThinkingContent](block); ok {
			b.WriteString(v.Thinking)
		}
	}
	return b.String()
}

func (m AssistantMessage) ToolCalls() []ToolCall {
	var calls []ToolCall
	for _, block := range m.Content {
		if call, ok := valueAs[ToolCall](block); ok {
			calls = append(calls, call)
		}
	}
	return calls
}

func (m AssistantMessage) validate() error {
	switch m.StopReason {
	case StopPending, StopNormal, StopLength, StopToolUse, StopError, StopAborted:
	default:
		return fmt.Errorf("unknown stop reason %q", m.StopReason)
	}
	seen := make(map[string]bool)
	for _, call := range m.ToolCalls() {
		if seen[call.ID] {
			return fmt.Errorf("duplicate tool call ID %q", call.ID)
		}
		seen[call.ID] = true
	}
	return nil
}

func (m ToolResultMessage) validate() error {
	if m.ToolCallID == "" || m.ToolName == "" {
		return errors.New("tool result requires a call ID and tool name")
	}
	return nil
}
