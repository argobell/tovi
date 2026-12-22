package agent

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"

	"github.com/argobell/tovi/ai"
)

type eventJSON[T any] struct {
	Type   EventType `json:"type"`
	Fields T         `json:",embed"`
}

func tagged[T any](kind EventType, fields T) eventJSON[T] {
	return eventJSON[T]{kind, fields}
}

func (e AgentStartEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(eventJSON[struct{}]{Type: e.Type()})
}
func (e TurnStartEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(eventJSON[struct{}]{Type: e.Type()})
}

func (e AgentEndEvent) MarshalJSON() ([]byte, error) {
	for _, m := range e.Messages {
		if missing(m) {
			return nil, errors.New("nil agent message")
		}
	}
	type fields AgentEndEvent
	return json.Marshal(tagged(e.Type(), fields(e)))
}
func (e TurnEndEvent) MarshalJSON() ([]byte, error) {
	if missing(e.Message) {
		return nil, errors.New("missing turn message")
	}
	type fields TurnEndEvent
	return json.Marshal(tagged(e.Type(), fields(e)))
}

func missing(m ai.Message) bool {
	v := reflect.ValueOf(m)
	return !v.IsValid() || v.Kind() == reflect.Pointer && v.IsNil()
}

func marshalMessage(kind EventType, m ai.Message) ([]byte, error) {
	if missing(m) {
		return nil, errors.New("missing event message")
	}
	return json.Marshal(tagged(kind, messageFields{m}))
}
func (e MessageStartEvent) MarshalJSON() ([]byte, error) { return marshalMessage(e.Type(), e.Message) }
func (e MessageEndEvent) MarshalJSON() ([]byte, error)   { return marshalMessage(e.Type(), e.Message) }

func validateCall(id, name string, args jsontext.Value) error {
	return (ai.ToolCall{ID: id, Name: name, Arguments: args}).Validate()
}
func (e ToolExecutionStartEvent) MarshalJSON() ([]byte, error) {
	if err := validateCall(e.ToolCallID, e.ToolName, e.Args); err != nil {
		return nil, err
	}
	type fields ToolExecutionStartEvent
	return json.Marshal(tagged(e.Type(), fields(e)))
}
func (e ToolExecutionUpdateEvent) MarshalJSON() ([]byte, error) {
	if err := validateCall(e.ToolCallID, e.ToolName, e.Args); err != nil {
		return nil, err
	}
	if e.PartialResult.IsError {
		return nil, errors.New("only final results carry errors")
	}
	type fields ToolExecutionUpdateEvent
	return json.Marshal(tagged(e.Type(), fields(e)))
}

type endFields struct {
	ToolCallID string     `json:"toolCallId"`
	ToolName   string     `json:"toolName"`
	Result     ToolResult `json:"result"`
	IsError    *bool      `json:"isError"`
}

func (e ToolExecutionEndEvent) MarshalJSON() ([]byte, error) {
	if e.ToolCallID == "" || e.ToolName == "" {
		return nil, errors.New("missing tool ID or name")
	}
	return json.Marshal(tagged(e.Type(), endFields{e.ToolCallID, e.ToolName, e.Result, &e.Result.IsError}))
}

func decodeMessage[T ai.Message](data []byte, dst *T) error {
	m, err := ai.DecodeMessage(data)
	if err != nil {
		return err
	}
	value, ok := m.(T)
	if !ok {
		return fmt.Errorf("unexpected message %T", m)
	}
	*dst = value
	return nil
}

var messages = json.WithUnmarshalers(json.JoinUnmarshalers(
	json.UnmarshalFunc(decodeMessage[ai.Message]),
	json.UnmarshalFunc(decodeMessage[ai.AssistantMessage]),
	json.UnmarshalFunc(decodeMessage[ai.ToolResultMessage]),
))

// DecodeEvent selects a concrete payload and restores nested messages.
func DecodeEvent(data []byte) (Event, error) {
	var wire eventJSON[jsontext.Value]
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, err
	}
	decode := func(dst any) error {
		return json.Unmarshal(wire.Fields, dst, json.RejectUnknownMembers(true), messages)
	}
	switch wire.Type {
	case AgentStart, TurnStart:
		if wire.Fields != nil {
			return nil, errors.New("unexpected fields on start event")
		}
		if wire.Type == AgentStart {
			return AgentStartEvent{}, nil
		}
		return TurnStartEvent{}, nil
	case AgentEnd:
		var e AgentEndEvent
		if err := decode(&e); err != nil {
			return nil, err
		}
		if e.Messages == nil {
			return nil, errors.New("missing messages")
		}
		return e, nil
	case TurnEnd:
		var e TurnEndEvent
		if err := decode(&e); err != nil {
			return nil, err
		}
		if e.Message == nil || e.ToolResults == nil {
			return nil, errors.New("missing turn message or results")
		}
		return e, nil
	case MessageUpdate:
		var fields updateFields[jsontext.Value]
		if err := decode(&fields); err != nil {
			return nil, err
		}
		if fields.Message == nil {
			return nil, errors.New("missing assistant message")
		}
		update, err := decodeUpdate(fields.Event, fields.Message)
		if err != nil {
			return nil, err
		}
		return MessageUpdateEvent{Message: fields.Message, Event: update}, nil
	case MessageStart, MessageEnd:
		var f messageFields
		if err := decode(&f); err != nil {
			return nil, err
		}
		if f.Message == nil {
			return nil, errors.New("missing message")
		}
		if wire.Type == MessageStart {
			return MessageStartEvent(f), nil
		}
		return MessageEndEvent(f), nil
	case ToolExecutionStart:
		var e ToolExecutionStartEvent
		if err := decode(&e); err != nil {
			return nil, err
		}
		if err := validateCall(e.ToolCallID, e.ToolName, e.Args); err != nil {
			return nil, err
		}
		return e, nil
	case ToolExecutionUpdate:
		var e ToolExecutionUpdateEvent
		if err := decode(&e); err != nil {
			return nil, err
		}
		if e.PartialResult.Content == nil {
			return nil, errors.New("missing partial result")
		}
		if err := validateCall(e.ToolCallID, e.ToolName, e.Args); err != nil {
			return nil, err
		}
		return e, nil
	case ToolExecutionEnd:
		var f endFields
		if err := decode(&f); err != nil {
			return nil, err
		}
		if f.IsError == nil || f.ToolCallID == "" || f.ToolName == "" || f.Result.Content == nil {
			return nil, errors.New("incomplete tool end event")
		}
		f.Result.IsError = *f.IsError
		return ToolExecutionEndEvent{ToolCallID: f.ToolCallID, ToolName: f.ToolName, Result: f.Result}, nil
	default:
		return nil, fmt.Errorf("unknown event %q", wire.Type)
	}
}
