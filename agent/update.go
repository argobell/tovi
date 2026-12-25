package agent

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/argobell/tovi/ai"
)

type updateFields[T any] struct {
	Message *ai.AssistantMessage `json:"message"`
	Event   T                    `json:"assistantMessageEvent,omitzero"`
}

type textDelta struct {
	Delta *string `json:"delta"`
}
type thinkingDelta struct {
	Delta     *string `json:"delta"`
	Signature string  `json:"thinkingSignature,omitempty"`
}
type toolCallStart struct {
	Index *int   `json:"index"`
	ID    string `json:"id"`
	Name  string `json:"name"`
}
type toolCallDelta struct {
	Index *int    `json:"index"`
	Delta *string `json:"delta"`
}
type toolCallEnd[T any] struct {
	Index *int `json:"index"`
	Call  T    `json:"toolCall"`
}

func (e MessageUpdateEvent) MarshalJSON() ([]byte, error) {
	if e.Message == nil {
		return nil, errors.New("missing assistant message")
	}
	delta, err := e.delta()
	if err != nil {
		return nil, err
	}
	return json.Marshal(tagged(e.Type(), updateFields[any]{Message: e.Message, Event: delta}))
}

func (e MessageUpdateEvent) MarshalDelta() ([]byte, error) {
	delta, err := e.delta()
	if err != nil {
		return nil, err
	}
	if delta == nil {
		return nil, errors.New("missing assistant message delta")
	}
	var usage *ai.Usage
	if e.Message != nil {
		usage = e.Message.Usage
	}
	return json.Marshal(tagged(e.Type(), struct {
		Event any       `json:"assistantMessageEvent"`
		Usage *ai.Usage `json:"usage,omitzero"`
	}{delta, usage}))
}

func (e MessageUpdateEvent) delta() (any, error) {
	switch v := e.Event.(type) {
	case nil:
		return nil, nil
	case ai.TextDelta:
		return tagged("text_delta", textDelta{&v.Delta}), nil
	case ai.ThinkingDelta:
		return tagged("thinking_delta", thinkingDelta{&v.Delta, v.ThinkingSignature}), nil
	case ai.ToolCallStart:
		if v.Index < 0 || v.ID == "" || v.Name == "" {
			return nil, errors.New("invalid tool call start")
		}
		return tagged("toolcall_start", toolCallStart{&v.Index, v.ID, v.Name}), nil
	case ai.ToolCallDelta:
		if v.Index < 0 {
			return nil, errors.New("invalid tool call index")
		}
		return tagged("toolcall_delta", toolCallDelta{&v.Index, &v.Delta}), nil
	case ai.ToolCallEnd:
		if v.Index < 0 {
			return nil, errors.New("invalid tool call index")
		}
		return tagged("toolcall_end", toolCallEnd[ai.ToolCall]{&v.Index, v.Call}), nil
	default:
		return nil, fmt.Errorf("unexpected message update %T", v)
	}
}

func decodeUpdate(data jsontext.Value, m *ai.AssistantMessage) (ai.StreamEvent, error) {
	if data == nil {
		return nil, nil
	}
	var event eventJSON[jsontext.Value]
	if err := json.Unmarshal(data, &event); err != nil {
		return nil, err
	}
	decode := func(v any) error { return json.Unmarshal(event.Fields, v, json.RejectUnknownMembers(true)) }
	switch event.Type {
	case "text_delta":
		var v textDelta
		if err := decode(&v); err != nil {
			return nil, err
		}
		if v.Delta != nil {
			return ai.TextDelta{Partial: m, Delta: *v.Delta}, nil
		}
	case "thinking_delta":
		var v thinkingDelta
		if err := decode(&v); err != nil {
			return nil, err
		}
		if v.Delta != nil {
			return ai.ThinkingDelta{Partial: m, Delta: *v.Delta, ThinkingSignature: v.Signature}, nil
		}
	case "toolcall_start":
		var v toolCallStart
		if err := decode(&v); err != nil {
			return nil, err
		}
		if v.Index != nil && *v.Index >= 0 && v.ID != "" && v.Name != "" {
			return ai.ToolCallStart{Partial: m, Index: *v.Index, ID: v.ID, Name: v.Name}, nil
		}
	case "toolcall_delta":
		var v toolCallDelta
		if err := decode(&v); err != nil {
			return nil, err
		}
		if v.Index != nil && *v.Index >= 0 && v.Delta != nil {
			return ai.ToolCallDelta{Partial: m, Index: *v.Index, Delta: *v.Delta}, nil
		}
	case "toolcall_end":
		var v toolCallEnd[jsontext.Value]
		if err := decode(&v); err != nil {
			return nil, err
		}
		block, err := ai.DecodeContent(v.Call)
		if err != nil {
			return nil, err
		}
		if call, ok := block.(ai.ToolCall); ok && v.Index != nil && *v.Index >= 0 {
			return ai.ToolCallEnd{Partial: m, Index: *v.Index, Call: call}, nil
		}
	}
	return nil, fmt.Errorf("invalid assistant update %q", event.Type)
}
