package ai

import (
	"encoding/json/jsontext"
	"errors"
)

// Tool describes a tool to the model. Execution belongs to the agent.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  jsontext.Value `json:"parameters"`
}

func (t Tool) Validate() error {
	if t.Name == "" || t.Description == "" {
		return errors.New("tool requires a name and description")
	}
	if !isObject(t.Parameters) {
		return errors.New("tool parameters must be a JSON object")
	}
	return nil
}

// ToolCall preserves arguments until the tool can decode its own schema.
type ToolCall struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Arguments        jsontext.Value `json:"arguments"`
	ThoughtSignature string         `json:"thoughtSignature,omitempty"`
}

func (c ToolCall) Validate() error {
	if c.ID == "" || c.Name == "" {
		return errors.New("tool call requires an ID and name")
	}
	if !isObject(c.Arguments) {
		return errors.New("tool arguments must be a JSON object")
	}
	return nil
}

func isObject(data jsontext.Value) bool { return data.Kind() == '{' && data.IsValid() }
