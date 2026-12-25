package ai

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"
)

func checkJSON(t *testing.T, v any, want string) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	got, expected := jsontext.Value(data), jsontext.Value(want)
	for _, v := range []*jsontext.Value{&got, &expected} {
		if err := v.Format(jsontext.ReorderRawObjects(true)); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(got, expected) {
		t.Errorf("got %s, want %s", data, want)
	}
}

func TestMessageJSON(t *testing.T) {
	for _, wire := range []string{
		`{"role":"user","content":[{"type":"text","text":"View image"},{"type":"image","data":"YWJj","mimeType":"image/png"},{"type":"image","data":"ZA==","mimeType":"image/jpeg"}],"timestamp":123}`,
		`{"role":"assistant","content":[],"timestamp":0,"stopReason":"stop"}`,
		`{"role":"assistant","content":[{"type":"thinking","thinking":"plan","redacted":false},{"type":"text","text":"ok"},{"type":"toolCall","id":"1","name":"read","arguments":{}}],"timestamp":42,"stopReason":"toolUse"}`,
		`{"role":"assistant","content":[],"timestamp":2,"stopReason":"error","errorMessage":"failed"}`,
		`{"role":"toolResult","content":[{"type":"image","data":"YQ==","mimeType":"image/png"}],"timestamp":5,"toolCallId":"1","toolName":"read","isError":false,"details":{"n":9007199254740993}}`,
	} {
		m, err := DecodeMessage([]byte(wire))
		if err != nil {
			t.Fatalf("%s: %v", wire, err)
		}
		checkJSON(t, m, wire)
	}
	checkJSON(t, AssistantMessage{StopReason: StopNormal}, `{"role":"assistant","content":[],"timestamp":0,"stopReason":"stop"}`)
}

func TestInvalidMessageJSON(t *testing.T) {
	for _, wire := range []string{
		`{"role":"unknown","timestamp":1,"content":[]}`,
		`{"role":"user","content":[]}`,
		`{"role":"user","timestamp":1,"content":null}`,
		`{"role":"user","timestamp":1,"content":[],"isError":false}`,
		`{"role":"user","timestamp":1,"content":[{"type":"thinking","thinking":"x"}]}`,
		`{"role":"user","timestamp":1,"content":[{"type":"toolCall","id":"1","name":"read","arguments":{}}]}`,
		`{"role":"assistant","timestamp":1,"stopReason":"stop","content":[{"type":"image","data":"YQ==","mimeType":"image/png"}]}`,
		`{"role":"assistant","timestamp":1,"stopReason":"unknown","content":[]}`,
		`{"role":"toolResult","timestamp":1,"content":[],"toolName":"read","isError":true}`,
	} {
		if _, err := DecodeMessage([]byte(wire)); err == nil {
			t.Errorf("accepted %s", wire)
		}
	}
}

func TestInvalidTranscript(t *testing.T) {
	for _, wire := range []string{
		`null`, `{}`, `[null]`, `[{"role":"user","timestamp":1,"content":[{"type":"unknown"}]}]`,
		`[{"role":"toolResult","content":[{"type":"thinking","thinking":"x"}],"timestamp":5,"toolCallId":"a","toolName":"read","isError":false}]`,
		`[{"role":"assistant","content":[],"timestamp":"now","stopReason":"stop"}]`,
	} {
		if _, err := DecodeMessages([]byte(wire)); err == nil {
			t.Errorf("accepted %s", wire)
		}
	}
}

func TestStrictJSON(t *testing.T) {
	for _, wire := range []string{
		`{"role":"user","timestamp":1,"Timestamp":2,"content":[]}`,
		`{"role":"user","timestamp":1,"timestamp":2,"content":[]}`,
		`{"role":"user","timestamp":1,"content":[{"type":"text","Text":"wrong case"}]}`,
		`{"role":"user","timestamp":1,"content":[null]}`,
		`{"role":"assistant","timestamp":1,"stopReason":"toolUse","content":[{"type":"toolCall","id":"c","name":"read","arguments":{"x":1,"x":2}}]}`,
		`{"role":"toolResult","timestamp":0,"toolName":"read","toolCallId":"a","content":[]}`,
	} {
		if _, err := DecodeMessage([]byte(wire)); err == nil {
			t.Errorf("accepted %s", wire)
		}
	}
}

func TestOptionalDetails(t *testing.T) {
	for _, details := range []string{"{}", "[]", `{"n":9007199254740993,"values":[false,null]}`} {
		wire := `{"role":"toolResult","content":[],"toolCallId":"a","toolName":"read","timestamp":0,"isError":false,"details":` + details + "}"
		m, err := DecodeMessage([]byte(wire))
		if err != nil {
			t.Fatal(err)
		}
		checkJSON(t, m, wire)
	}
}
