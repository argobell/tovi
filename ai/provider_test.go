package ai

import (
	"encoding/json/v2"
	"reflect"
	"testing"
)

func TestResponseMetadata(t *testing.T) {
	m := NewAssistantMessage(TextContent{Text: "answer"})
	m.Model = "model"
	m.Provider = "test"
	m.Usage = &Usage{Input: 10, Output: 2, CacheRead: 3, Total: 12}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeMessage(data)
	if err != nil || !reflect.DeepEqual(decoded, m) {
		t.Fatalf("%s: %v", data, err)
	}
}
