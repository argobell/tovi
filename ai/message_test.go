package ai

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"
	"time"
)

func TestMessageHelpers(t *testing.T) {
	start := time.Now().UnixMilli()
	image := ImageContent{Data: "YWJj", MIMEType: "image/png"}
	user := NewUserMessage(TextContent{Text: "look"}, image, TextContent{Text: " here"})
	if user.Timestamp < start || user.Timestamp > time.Now().UnixMilli() || user.Text() != "look here" {
		t.Fatalf("user = %+v", user)
	}
	call := ToolCall{ID: "a", Name: "read", Arguments: jsontext.Value(`{}`)}
	second := call
	second.ID = "b"
	reply := NewAssistantMessage(ThinkingContent{Thinking: "plan"}, TextContent{Text: "Reading."}, call, second)
	calls := reply.ToolCalls()
	if reply.Text() != "Reading." || reply.ThinkingText() != "plan" || len(calls) != 2 || calls[1].ID != "b" {
		t.Fatalf("reply = %+v", reply)
	}
	for _, reason := range []StopReason{StopNormal, StopLength, StopToolUse, StopError, StopAborted} {
		reply.StopReason = reason
		if _, err := json.Marshal(reply); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := json.Marshal(NewAssistantMessage(call, call)); err == nil {
		t.Error("accepted duplicate ID")
	}
	if _, err := json.Marshal(NewUserMessage(nil)); err == nil {
		t.Error("accepted nil content")
	}
}

func TestTranscript(t *testing.T) {
	call := ToolCall{ID: "a", Name: "read", Arguments: jsontext.Value(`{}`)}
	second := call
	second.ID = "b"
	messages := []Message{
		NewAssistantMessage(call, second),
		NewToolResultMessage("b", "read", TextContent{Text: "second"}),
		NewToolResultMessage("a", "read", TextContent{Text: "first"}),
	}
	data, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeMessages(data)
	if err != nil {
		t.Fatal(err)
	}
	calls := got[0].(AssistantMessage).ToolCalls()
	for i, id := range []string{"b", "a"} {
		result := got[i+1].(ToolResultMessage)
		if result.ToolCallID != id || result.ToolCallID != calls[1-i].ID {
			t.Fatalf("unexpected result %+v", result)
		}
	}
}

func TestPointerBlocks(t *testing.T) {
	text := &TextContent{Text: "hello"}
	thinking := &ThinkingContent{Thinking: "plan"}
	call := &ToolCall{ID: "a", Name: "read", Arguments: jsontext.Value(`{}`)}
	m := NewAssistantMessage(text, thinking, call)
	if m.Text() != "hello" || m.ThinkingText() != "plan" || len(m.ToolCalls()) != 1 {
		t.Fatal("pointer blocks skipped")
	}
	var missing *ImageContent
	if _, err := json.Marshal(NewUserMessage(missing)); err == nil {
		t.Error("accepted nil image")
	}
}
