package agent

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"
)

func TestEventJSON(t *testing.T) {
	const reply = `{"role":"assistant","content":[],"stopReason":"stop","timestamp":42}`
	const result = `{"role":"toolResult","content":[],"toolCallId":"a","toolName":"read","isError":true,"timestamp":43}`
	for _, wire := range []string{
		`{"type":"agent_start"}`,
		`{"type":"agent_end","messages":[` + reply + "," + result + `]}`,
		`{"type":"turn_start"}`,
		`{"type":"turn_end","message":` + reply + `,"toolResults":[` + result + `]}`,
		`{"type":"message_start","message":` + reply + `}`,
		`{"type":"message_update","message":` + reply + `}`,
		`{"type":"message_end","message":` + reply + `}`,
		`{"type":"tool_execution_start","toolCallId":"a","toolName":"read","args":{"path":"README.md"}}`,
		`{"type":"tool_execution_update","toolCallId":"a","toolName":"read","args":{},"partialResult":{"content":[{"type":"text","text":"reading"}],"details":{"bytes":3}}}`,
		`{"type":"tool_execution_end","toolCallId":"a","toolName":"read","result":{"content":[]},"isError":true}`,
	} {
		checkEventJSON(t, wire)
	}
}

func checkEventJSON(t *testing.T, wire string) {
	t.Helper()
	event, err := DecodeEvent([]byte(wire))
	if err != nil {
		t.Fatalf("%s: %v", wire, err)
	}
	if end, ok := event.(ToolExecutionEndEvent); ok && !end.Result.IsError {
		t.Error("lost tool failure")
	}
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	got, want := jsontext.Value(data), jsontext.Value(wire)
	for _, v := range []*jsontext.Value{&got, &want} {
		if err := v.Format(jsontext.ReorderRawObjects(true)); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(got, want) {
		t.Errorf("got %s, want %s", data, wire)
	}
}

func TestInvalidEventJSON(t *testing.T) {
	for _, wire := range []string{
		`{"type":"agent_start","type":"agent_start"}`,
		`{"type":"agent_end","Messages":[]}`,
		`{"type":"agent_end","messages":[null]}`,
		`{"type":"turn_end","message":{"role":"user","content":[],"timestamp":1},"toolResults":[{"role":"user","content":[],"timestamp":1}]}`,
		`{"type":"unknown"}`, `{"type":"agent_start","turn":1}`, `{"type":"message_start"}`,
		`{"type":"turn_end","message":{"role":"unknown"},"toolResults":[]}`,
		`{"type":"tool_execution_update","toolCallId":"a","toolName":"read","args":{}}`,
		`{"type":"tool_execution_end","toolCallId":"a","toolName":"read","result":{"content":[]}}`,
		`{"type":"tool_execution_end","toolCallId":"a","toolName":"read","isError":true,"result":{"content":[],"isError":false}}`,
	} {
		if _, err := DecodeEvent([]byte(wire)); err == nil {
			t.Errorf("accepted %s", wire)
		}
	}
}

func TestToolResultDetails(t *testing.T) {
	for _, details := range []string{`{}`, `[]`, `{"n":9007199254740993}`} {
		wire := `{"type":"tool_execution_end","toolCallId":"a","toolName":"read","isError":false,"result":{"content":[],"details":` + details + `}}`
		e, err := DecodeEvent([]byte(wire))
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(e)
		if err != nil || !bytes.Contains(data, []byte(`"details":`+details)) {
			t.Fatalf("lost details: %s %v", data, err)
		}
	}
}

func TestInvalidNestedJSON(t *testing.T) {
	for _, wire := range []string{
		`{"type":"agent_end","messages":null}`,
		`{"type":"tool_execution_end","toolCallId":"a","toolName":"read","isError":null,"result":{"content":[]}}`,
		`{"type":"tool_execution_end","toolCallId":"a","toolName":"read","isError":false,"result":{"content":[null]}}`,
		`{"type":"tool_execution_end","toolCallId":"a","toolName":"read","isError":false,"result":{"content":[{"type":"thinking","thinking":"x"}]}}`,
		`{"type":"tool_execution_start","toolCallId":"a","toolName":"read","args":null}`,
		`{"type":"message_update","message":null}`,
	} {
		if _, err := DecodeEvent([]byte(wire)); err == nil {
			t.Errorf("accepted %s", wire)
		}
	}
}

func TestMessageUpdateJSON(t *testing.T) {
	const reply = `{"role":"assistant","content":[],"stopReason":"pending","timestamp":42}`
	for _, update := range []string{
		`{"type":"text_delta","delta":"hi"}`,
		`{"type":"thinking_delta","delta":"plan","thinkingSignature":"reasoning_content"}`,
		`{"type":"toolcall_start","index":0,"id":"a","name":"read"}`,
		`{"type":"toolcall_delta","index":0,"delta":"{"}`,
		`{"type":"toolcall_end","index":0,"toolCall":{"type":"toolCall","id":"a","name":"read","arguments":{}}}`,
	} {
		wire := `{"type":"message_update","message":` + reply + `,"assistantMessageEvent":` + update + `}`
		checkEventJSON(t, wire)
	}
}

func TestInvalidMessageUpdate(t *testing.T) {
	const prefix = `{"type":"message_update","message":{"role":"assistant","content":[],"stopReason":"pending","timestamp":42},"assistantMessageEvent":`
	for _, payload := range []string{
		`null`, `{"type":"start"}`, `{"type":"done"}`,
		`{"type":"text_delta"}`, `{"type":"thinking_delta","delta":null}`,
		`{"type":"text_delta","delta":"hi","index":0}`,
		`{"type":"toolcall_start","index":0,"id":"a"}`,
		`{"type":"toolcall_delta","index":-1,"delta":"{"}`,
		`{"type":"toolcall_delta","delta":"{"}`,
		`{"type":"toolcall_end","index":0,"toolCall":{"type":"text","text":"no"}}`,
		`{"type":"toolcall_end","index":0,"toolCall":{"type":"toolCall","id":"c","name":"lookup","arguments":[]}}`,
	} {
		if _, err := DecodeEvent([]byte(prefix + payload + "}")); err == nil {
			t.Errorf("accepted %s", payload)
		}
	}
}
