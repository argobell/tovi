package jsonl

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
)

func TestMarshalEvent(t *testing.T) {
	call := ai.ToolCall{ID: "a", Name: "read", Arguments: []byte(`{"path":"f"}`)}
	reply := ai.NewAssistantMessage(call)
	reply.StopReason = ai.StopToolUse
	result := agent.ToolResult{Content: []ai.ToolResultContent{ai.Text("done")}}
	msg := result.Message(call)
	msg.Timestamp = 42
	for _, tt := range []struct {
		event agent.Event
		want  string
	}{
		{agent.AgentStartEvent{}, `{"type":"agent_start"}`},
		{agent.TurnStartEvent{}, `{"type":"turn_start"}`},
		{agent.MessageStartEvent{Message: ai.NewUserMessage(ai.Text("input"))}, `{"type":"message_start","role":"user"}`},
		{agent.MessageStartEvent{Message: &reply}, `{"type":"message_start","role":"assistant"}`},
		{agent.MessageStartEvent{Message: msg}, `{"type":"message_start","role":"toolResult","toolCallId":"a"}`},
		{agent.MessageEndEvent{Message: msg}, `{"type":"message_end","message":{"role":"toolResult","toolCallId":"a","toolName":"read","content":[{"type":"text","text":"done"}],"isError":false,"timestamp":42}}`},
		{agent.ToolExecutionStartEvent{ToolCallID: "a", ToolName: "read", Args: call.Arguments},
			`{"type":"tool_execution_start","toolCallId":"a","toolName":"read","args":{"path":"f"}}`},
		{agent.ToolExecutionUpdateEvent{ToolCallID: "a", ToolName: "read", Args: call.Arguments, PartialResult: result},
			`{"type":"tool_execution_update","toolCallId":"a","toolName":"read","partialResult":{"content":[{"type":"text","text":"done"}]}}`},
		{agent.NewToolExecutionEndEvent(call, result), `{"type":"tool_execution_end","toolCallId":"a","toolName":"read","isError":false}`},
		{agent.NewToolExecutionEndEvent(call, agent.ToolResult{IsError: true}), `{"type":"tool_execution_end","toolCallId":"a","toolName":"read","isError":true}`},
		{agent.TurnEndEvent{Message: reply, ToolResults: []ai.ToolResultMessage{msg}}, `{"type":"turn_end","stopReason":"toolUse"}`},
		{agent.TurnEndEvent{Message: &reply}, `{"type":"turn_end","stopReason":"toolUse"}`},
		{agent.AgentEndEvent{Messages: []ai.Message{reply, msg}}, `{"type":"agent_end"}`},
		{&agent.AgentEndEvent{Messages: []ai.Message{reply, msg}}, `{"type":"agent_end"}`},
	} {
		data, err := MarshalEvent(tt.event)
		got, want := jsontext.Value(data), jsontext.Value(tt.want)
		if err != nil || bytes.Contains(data, []byte("\n")) || got.Canonicalize() != nil || want.Canonicalize() != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: got %s, want %s, err %v", tt.event.Type(), data, tt.want, err)
		}
	}
}

type unknownEvent struct{}

func (unknownEvent) Type() agent.EventType { return "unknown" }

func TestInvalidEvent(t *testing.T) {
	for _, e := range []coding.Event{
		nil, unknownEvent{}, (*agent.AgentEndEvent)(nil), agent.MessageStartEvent{},
		agent.MessageStartEvent{Message: (*ai.UserMessage)(nil)},
		agent.MessageUpdateEvent{Message: &ai.AssistantMessage{}},
		agent.TurnEndEvent{Message: ai.NewUserMessage()}, agent.TurnEndEvent{Message: (*ai.AssistantMessage)(nil)},
	} {
		if _, err := MarshalEvent(e); err == nil {
			t.Errorf("accepted %T", e)
		}
	}
}

func TestMessageUpdate(t *testing.T) {
	m := ai.NewAssistantMessage(ai.Text(strings.Repeat("x", 1<<20)))
	m.Usage = &ai.Usage{Output: 5}
	for _, delta := range []ai.StreamEvent{
		ai.TextDelta{Delta: "hello\n世界"},
		ai.ThinkingDelta{Delta: "check", ThinkingSignature: "reasoning_content"},
		ai.ToolCallStart{ID: "a", Name: "read"},
		ai.ToolCallDelta{Delta: "{"},
		ai.ToolCallEnd{Call: ai.ToolCall{ID: "a", Name: "read", Arguments: []byte("{}")}},
	} {
		update := agent.MessageUpdateEvent{Message: &m, Event: delta}
		data, err := MarshalEvent(&update)
		if err != nil || len(data) > 512 {
			t.Fatalf("%T: %d bytes, %v", delta, len(data), err)
		}
		var got struct {
			Type  agent.EventType `json:"type"`
			Usage ai.Usage        `json:"usage"`
			Delta jsontext.Value  `json:"assistantMessageEvent"`
		}
		if err := json.Unmarshal(data, &got, json.RejectUnknownMembers(true)); err != nil || got.Type != agent.MessageUpdate || got.Usage != *m.Usage {
			t.Fatalf("%s: %v", data, err)
		}
		var full struct {
			Delta jsontext.Value `json:"assistantMessageEvent"`
		}
		sdk, err := json.Marshal(agent.MessageUpdateEvent{Message: &ai.AssistantMessage{StopReason: ai.StopPending}, Event: delta})
		if err != nil || json.Unmarshal(sdk, &full) != nil || !bytes.Equal(got.Delta, full.Delta) {
			t.Fatalf("CLI %s, SDK %s, %v", data, sdk, err)
		}
	}
}

func BenchmarkMessageUpdate(b *testing.B) {
	for _, size := range []int{4, 4096} {
		m := ai.NewAssistantMessage()
		update := agent.MessageUpdateEvent{Message: &m, Event: ai.TextDelta{Delta: strings.Repeat("x", size)}}
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			for b.Loop() {
				if _, err := MarshalEvent(update); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
