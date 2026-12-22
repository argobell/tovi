package agent

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/argobell/tovi/ai"
)

func TestInvalidEvent(t *testing.T) {
	m := ai.NewAssistantMessage()
	for _, e := range []Event{
		AgentEndEvent{Messages: []ai.Message{nil}}, TurnEndEvent{}, MessageStartEvent{}, MessageUpdateEvent{}, MessageEndEvent{},
		MessageUpdateEvent{Message: &m, Event: ai.Start{}},
		MessageUpdateEvent{Message: &m, Event: ai.Done{}},
		MessageUpdateEvent{Message: &m, Event: ai.ToolCallStart{ID: "a"}},
		MessageUpdateEvent{Message: &m, Event: ai.ToolCallDelta{Index: -1}},
		MessageUpdateEvent{Message: &m, Event: ai.ToolCallEnd{Index: -1}},
		ToolExecutionStartEvent{ToolCallID: "a", ToolName: "read", Args: jsontext.Value("[]")},
		ToolExecutionUpdateEvent{ToolName: "read", Args: jsontext.Value("{}")},
		ToolExecutionEndEvent{ToolCallID: "a"},
	} {
		if _, err := json.Marshal(e); err == nil {
			t.Errorf("accepted invalid %s", e.Type())
		}
	}
}

func TestToolFailure(t *testing.T) {
	call := ai.ToolCall{ID: "a", Name: "read", Arguments: jsontext.Value(`{}`)}
	failed := ToolResult{IsError: true, Content: []ai.ToolResultContent{ai.TextContent{Text: "not found"}}}
	end := NewToolExecutionEndEvent(call, failed)
	data, err := json.Marshal(end)
	if err != nil {
		t.Fatal(err)
	}
	event, err := DecodeEvent(data)
	if err != nil {
		t.Fatal(err)
	}
	got := event.(ToolExecutionEndEvent)
	if !got.Result.IsError || got.Result.Text() != "not found" {
		t.Fatalf("lost failure: %s", data)
	}
	end.Result.IsError = false
	data, err = json.Marshal(end)
	if err != nil || !bytes.Contains(data, []byte(`"isError":false`)) {
		t.Fatalf("status did not follow result: %s %v", data, err)
	}
}

func TestInvalidNestedResults(t *testing.T) {
	var missing *ai.UserMessage
	for _, e := range []Event{
		MessageStartEvent{Message: missing},
		TurnEndEvent{Message: ai.NewAssistantMessage(), ToolResults: []ai.ToolResultMessage{{}}},
		ToolExecutionUpdateEvent{ToolCallID: "a", ToolName: "read", Args: jsontext.Value(`{}`), PartialResult: ToolResult{IsError: true}},
		ToolExecutionEndEvent{ToolCallID: "a", ToolName: "read", Result: ToolResult{Content: []ai.ToolResultContent{nil}}},
	} {
		if _, err := json.Marshal(e); err == nil {
			t.Errorf("accepted invalid %s", e.Type())
		}
	}
}

func TestMessageUpdatePartial(t *testing.T) {
	provider := &ai.FakeProvider{Responses: []ai.FakeResponse{{Events: []ai.StreamEvent{
		ai.Start{}, ai.TextDelta{Delta: "hello"}, ai.Done{},
	}}}}
	for event, err := range provider.Stream(t.Context(), ai.Request{}) {
		if err != nil {
			t.Fatal(err)
		}
		delta, ok := event.(ai.TextDelta)
		if !ok {
			continue
		}
		wire, err := json.Marshal(MessageUpdateEvent{Message: delta.Partial, Event: delta})
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := DecodeEvent(wire)
		if err != nil {
			t.Fatal(err)
		}
		update := decoded.(MessageUpdateEvent)
		text := update.Event.(ai.TextDelta)
		if text.Partial != update.Message || text.Delta != "hello" || update.Message.Text() != "hello" || update.Message.StopReason != ai.StopPending {
			t.Fatalf("lost update: %s", wire)
		}
		return
	}
	t.Fatal("missing text update")
}
