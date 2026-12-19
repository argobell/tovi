package ai

import (
	"encoding/json/jsontext"
	"testing"
)

func TestTool(t *testing.T) {
	tool := Tool{Name: "read", Description: "Read file", Parameters: jsontext.Value(`{"type":"object"}`)}
	if err := tool.Validate(); err != nil {
		t.Fatal(err)
	}
	checkJSON(t, tool, `{"name":"read","description":"Read file","parameters":{"type":"object"}}`)
	for _, bad := range []string{"", "null", "[]", "{", "false"} {
		tool.Parameters = jsontext.Value(bad)
		call := ToolCall{ID: "a", Name: "read", Arguments: tool.Parameters}
		if tool.Validate() == nil || call.Validate() == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
