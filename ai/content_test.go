package ai

import (
	"encoding/json/v2"
	"testing"
)

func TestUserContent(t *testing.T) {
	m := NewUserMessage(Text("look"), Image([]byte("abc"), "image/png"))
	checkJSON(t, m.Content, `[{"type":"text","text":"look"},{"type":"image","data":"YWJj","mimeType":"image/png"}]`)
}

func TestContentJSON(t *testing.T) {
	for _, wire := range []string{
		`{"type":"text","text":"hello","textSignature":"s"}`,
		`{"type":"image","data":"YWJj","mimeType":"image/png"}`,
		`{"type":"thinking","thinking":"","thinkingSignature":"opaque","redacted":true}`,
		`{"type":"toolCall","id":"a","name":"read","arguments":{"id":9007199254740993,"options":[true,null]},"thoughtSignature":"sig"}`,
	} {
		block, err := DecodeContent([]byte(wire))
		if err != nil {
			t.Fatal(err)
		}
		checkJSON(t, block, wire)
	}
}

func TestInvalidContent(t *testing.T) {
	for _, wire := range []string{
		`{"type":"audio"}`, `{"type":"text"}`, `{"type":"text","text":"","extra":1}`,
		`{"type":"image","data":"!","mimeType":"image/png"}`,
		`{"type":"image","data":"YWJj","mimeType":"text/plain"}`,
		`{"type":"toolCall","id":"a","name":"read","arguments":[]}`,
	} {
		if _, err := DecodeContent([]byte(wire)); err == nil {
			t.Errorf("accepted %s", wire)
		}
	}
	for _, image := range []ImageContent{
		{},
		{Data: "!", MIMEType: "image/png"},
		Image([]byte("abc"), "text/plain"),
	} {
		if _, err := json.Marshal(image); err == nil {
			t.Errorf("encoded invalid image %+v", image)
		}
	}
}
