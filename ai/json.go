package ai

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
)

type blockJSON[T any] struct {
	Type   string `json:"type"`
	Fields T      `json:",embed"`
}

func (v TextContent) MarshalJSON() ([]byte, error) {
	type fields TextContent
	return json.Marshal(blockJSON[fields]{"text", fields(v)})
}
func (v ThinkingContent) MarshalJSON() ([]byte, error) {
	type fields ThinkingContent
	return json.Marshal(blockJSON[fields]{"thinking", fields(v)})
}
func (v ImageContent) MarshalJSON() ([]byte, error) {
	if v.Data == "" || v.MIMEType == "" {
		return nil, errors.New("missing image data or MIME type")
	}
	type fields ImageContent
	return json.Marshal(blockJSON[fields]{"image", fields(v)})
}
func (v ToolCall) MarshalJSON() ([]byte, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	type fields ToolCall
	return json.Marshal(blockJSON[fields]{"toolCall", fields(v)})
}

// DecodeContent validates input once, including image data and tool arguments.
func DecodeContent(data []byte) (Content, error) {
	var b blockJSON[jsontext.Value]
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, err
	}
	strict := json.RejectUnknownMembers(true)
	switch b.Type {
	case "text":
		var v struct {
			Text      *string `json:"text"`
			Signature string  `json:"textSignature"`
		}
		if err := json.Unmarshal(b.Fields, &v, strict); err != nil {
			return nil, err
		}
		if v.Text == nil {
			return nil, errors.New("missing text")
		}
		return TextContent{Text: *v.Text, TextSignature: v.Signature}, nil
	case "thinking":
		var v struct {
			Thinking  *string `json:"thinking"`
			Signature string  `json:"thinkingSignature"`
			Redacted  bool    `json:"redacted"`
		}
		if err := json.Unmarshal(b.Fields, &v, strict); err != nil {
			return nil, err
		}
		if v.Thinking == nil {
			return nil, errors.New("missing thinking")
		}
		return ThinkingContent{Thinking: *v.Thinking, ThinkingSignature: v.Signature, Redacted: v.Redacted}, nil
	case "image":
		var v ImageContent
		if err := json.Unmarshal(b.Fields, &v, strict); err != nil {
			return nil, err
		}
		if err := v.Validate(); err != nil {
			return nil, err
		}
		return v, nil
	case "toolCall":
		var v ToolCall
		if err := json.Unmarshal(b.Fields, &v, strict); err != nil {
			return nil, err
		}
		if err := v.Validate(); err != nil {
			return nil, err
		}
		return v, nil
	default:
		return nil, fmt.Errorf("unknown content type %q", b.Type)
	}
}

func decodeBlock[T Content](data []byte, dst *T) error {
	block, err := DecodeContent(data)
	if err != nil {
		return err
	}
	v, ok := block.(T)
	if !ok {
		return fmt.Errorf("unexpected block %T", block)
	}
	*dst = v
	return nil
}

// A nil pointer inside an interface would silently encode as JSON null.
func (blocks Blocks[T]) MarshalJSON() ([]byte, error) {
	for i, b := range blocks {
		v := reflect.ValueOf(b)
		if !v.IsValid() || v.Kind() == reflect.Pointer && v.IsNil() {
			return nil, fmt.Errorf("nil block %d", i)
		}
	}
	return json.Marshal([]T(blocks))
}

func (blocks *Blocks[T]) UnmarshalJSON(data []byte) error {
	var values []T
	if err := json.Unmarshal(data, &values, json.WithUnmarshalers(json.UnmarshalFunc(decodeBlock[T]))); err != nil {
		return err
	}
	*blocks = values
	return nil
}

type messageJSON[T any] struct {
	Role   Role `json:"role"`
	Fields T    `json:",embed"`
}

func (m UserMessage) MarshalJSON() ([]byte, error) {
	type fields UserMessage
	return json.Marshal(messageJSON[fields]{m.Role(), fields(m)})
}
func (m AssistantMessage) MarshalJSON() ([]byte, error) {
	if err := m.validate(); err != nil {
		return nil, err
	}
	type fields AssistantMessage
	return json.Marshal(messageJSON[fields]{m.Role(), fields(m)})
}
func (m ToolResultMessage) MarshalJSON() ([]byte, error) {
	if err := m.validate(); err != nil {
		return nil, err
	}
	type fields ToolResultMessage
	return json.Marshal(messageJSON[fields]{m.Role(), fields(m)})
}

// DecodeMessage selects a role before decoding its permitted fields.
func DecodeMessage(data []byte) (Message, error) {
	var head struct {
		Role      Role           `json:"role"`
		Timestamp *int64         `json:"timestamp"`
		Fields    jsontext.Value `json:",embed"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, err
	}
	if head.Timestamp == nil {
		return nil, errors.New("missing timestamp")
	}
	strict := json.RejectUnknownMembers(true)
	switch head.Role {
	case User:
		var m UserMessage
		if err := json.Unmarshal(head.Fields, &m, strict); err != nil {
			return nil, err
		}
		if m.Content == nil {
			return nil, errors.New("missing user content")
		}
		m.Timestamp = *head.Timestamp
		return m, nil
	case Assistant:
		var m AssistantMessage
		if err := json.Unmarshal(head.Fields, &m, strict); err != nil {
			return nil, err
		}
		if m.Content == nil {
			return nil, errors.New("missing assistant content")
		}
		if err := m.validate(); err != nil {
			return nil, err
		}
		m.Timestamp = *head.Timestamp
		return m, nil
	case ToolResult:
		var v struct {
			ID      string                    `json:"toolCallId"`
			Name    string                    `json:"toolName"`
			Content Blocks[ToolResultContent] `json:"content"`
			Details jsontext.Value            `json:"details"`
			IsError *bool                     `json:"isError"`
		}
		if err := json.Unmarshal(head.Fields, &v, strict); err != nil {
			return nil, err
		}
		if v.Content == nil || v.IsError == nil {
			return nil, errors.New("missing tool result content or isError")
		}
		m := ToolResultMessage{ToolCallID: v.ID, ToolName: v.Name, Content: v.Content, Details: v.Details, IsError: *v.IsError, Timestamp: *head.Timestamp}
		if err := m.validate(); err != nil {
			return nil, err
		}
		return m, nil
	default:
		return nil, fmt.Errorf("unknown role %q", head.Role)
	}
}

func DecodeMessages(data []byte) ([]Message, error) {
	var messages []Message
	decode := json.UnmarshalFunc(func(data []byte, dst *Message) error {
		m, err := DecodeMessage(data)
		*dst = m
		return err
	})
	if err := json.Unmarshal(data, &messages, json.WithUnmarshalers(decode)); err != nil {
		return nil, err
	}
	if messages == nil {
		return nil, errors.New("messages must be an array")
	}
	return messages, nil
}
