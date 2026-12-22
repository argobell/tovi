package ai

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// OpenAI streams responses from a Chat Completions endpoint.
type OpenAI struct {
	config OpenAIConfig
	client *http.Client
}

// NewOpenAI uses http.DefaultClient when client is nil. Set a context deadline
// or supply a client with a timeout to limit the duration of a stream.
func NewOpenAI(config OpenAIConfig, client *http.Client) *OpenAI {
	if client == nil {
		client = http.DefaultClient
	}
	config.BaseURL = baseURL(config.BaseURL)
	return &OpenAI{config: config, client: client}
}

func (p *OpenAI) Stream(ctx context.Context, r Request) iter.Seq2[StreamEvent, error] {
	return func(yield func(StreamEvent, error) bool) {
		response := newResponse(r.Model)
		// The consumer may cancel or break between two deltas in one frame.
		emit := func(e StreamEvent) bool {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return false
			}
			return yield(response.update(e), nil)
		}
		if err := p.stream(ctx, r, emit); err != nil {
			yield(nil, cmp.Or(ctx.Err(), err))
		}
	}
}

func (p *OpenAI) stream(ctx context.Context, r Request, emit func(StreamEvent) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.config.APIKey == "" {
		return errors.New("missing OpenAI API key")
	}
	body, err := chatPayload(r)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.config.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid OpenAI endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+p.config.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("chat request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("chat request: HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	if !emit(Start{}) {
		return nil
	}
	return readChat(resp.Body, emit)
}

type chatMessage struct {
	Role       string     `json:"role"`
	Content    any        `json:"content"`
	ToolCalls  []chatCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}
type chatCall struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Function function `json:"function"`
}
type function struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

func chatPayload(r Request) ([]byte, error) {
	if r.Model.ID == "" {
		return nil, errors.New("missing model ID")
	}
	var messages []chatMessage
	if r.System != "" {
		messages = append(messages, chatMessage{Role: "system", Content: r.System})
	}
	// Chat accepts images on user messages. Keep parallel tool replies together
	// before forwarding any images as a follow-up user message.
	var pending []any
	flush := func() {
		if len(pending) > 0 {
			messages = append(messages, chatMessage{Role: "user", Content: pending})
			pending = nil
		}
	}
	for _, msg := range r.Messages {
		var out chatMessage
		if m, ok := valueAs[UserMessage](msg); ok {
			flush()
			out.Role = "user"
			parts, err := chatParts(m.Content, r.Model.SupportsImages)
			if err != nil {
				return nil, err
			}
			out.Content = parts
		} else if m, ok := valueAs[AssistantMessage](msg); ok {
			flush()
			if err := m.validate(); err != nil {
				return nil, err
			}
			out.Role = "assistant"
			out.Content = m.Text()
			for _, c := range m.ToolCalls() {
				if err := c.Validate(); err != nil {
					return nil, err
				}
				out.ToolCalls = append(out.ToolCalls, chatCall{ID: c.ID, Type: "function", Function: function{c.Name, string(c.Arguments)}})
			}
		} else if m, ok := valueAs[ToolResultMessage](msg); ok {
			if err := m.validate(); err != nil {
				return nil, err
			}
			out = chatMessage{Role: "tool", ToolCallID: m.ToolCallID, Content: m.Text()}
			for _, block := range m.Content {
				if image, ok := valueAs[ImageContent](block); ok {
					pending = append(pending, textPart("Image from tool call "+m.ToolCallID), imagePart(image, r.Model.SupportsImages))
				}
			}
		} else {
			return nil, errors.New("invalid chat message")
		}
		messages = append(messages, out)
	}
	flush()
	payload := map[string]any{"model": r.Model.ID, "messages": messages, "stream": true, "stream_options": map[string]bool{"include_usage": true}}
	if len(r.Tools) > 0 {
		tools := make([]map[string]any, 0, len(r.Tools))
		for _, tool := range r.Tools {
			if err := tool.Validate(); err != nil {
				return nil, err
			}
			tools = append(tools, map[string]any{"type": "function", "function": tool})
		}
		payload["tools"] = tools
	}
	return json.Marshal(payload)
}

func textPart(text string) any { return map[string]string{"type": "text", "text": text} }
func imagePart(image ImageContent, vision bool) any {
	if !vision {
		return textPart("[image omitted: model does not support image input]")
	}
	return map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:" + image.MIMEType + ";base64," + image.Data}}
}

func chatParts(blocks Blocks[UserContent], vision bool) ([]any, error) {
	parts := make([]any, 0, len(blocks))
	for _, b := range blocks {
		if text, ok := valueAs[TextContent](b); ok {
			parts = append(parts, textPart(text.Text))
		} else if image, ok := valueAs[ImageContent](b); ok {
			parts = append(parts, imagePart(image, vision))
		} else {
			return nil, errors.New("invalid user content")
		}
	}
	return parts, nil
}

type chatChunk struct {
	Error   *struct{} `json:"error"`
	Choices []struct {
		Index  int    `json:"index"`
		Finish string `json:"finish_reason"`
		Delta  struct {
			Content   string `json:"content"`
			Thinking  string `json:"reasoning_content"`
			Reasoning string `json:"reasoning"`
			Calls     []struct {
				Index    int      `json:"index"`
				ID       string   `json:"id"`
				Function function `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *struct {
		Input   int `json:"prompt_tokens"`
		Output  int `json:"completion_tokens"`
		Total   int `json:"total_tokens"`
		Details struct {
			Cached int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

// readChat consumes SSE frames until the terminal marker. The usage-only
// frame can arrive after finish_reason, so delay Done until then.
func readChat(body io.Reader, emit func(StreamEvent) bool) error {
	var final AssistantMessage
	calls := make(map[int]ToolCall)
	for data, err := range frames(body) {
		if err != nil {
			return err
		}
		if data == "[DONE]" {
			if final.StopReason == "" {
				return io.ErrUnexpectedEOF
			}
			emit(Done{Message: final})
			return nil
		}
		var chunk chatChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return errors.New("invalid chat stream JSON")
		}
		if chunk.Error != nil {
			return errors.New("provider reported a stream error")
		}
		if u := chunk.Usage; u != nil {
			final.Usage = &Usage{Input: u.Input, Output: u.Output, CacheRead: u.Details.Cached, Total: u.Total}
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if final.StopReason != "" || choice.Index != 0 || len(chunk.Choices) != 1 {
			return errors.New("unexpected chat choice")
		}
		d := choice.Delta
		if thought := cmp.Or(d.Thinking, d.Reasoning); thought != "" && !emit(ThinkingDelta{Delta: thought}) {
			return nil
		}
		if d.Content != "" && !emit(TextDelta{Delta: d.Content}) {
			return nil
		}
		for _, part := range d.Calls {
			i := part.Index
			if i < 0 {
				return errors.New("invalid tool call index")
			}
			call := calls[i]
			if call.ID != "" && part.ID != "" && call.ID != part.ID {
				return errors.New("tool call ID changed")
			}
			started := call.ID != "" && call.Name != ""
			if started && part.Function.Name != "" && call.Name != part.Function.Name {
				return errors.New("tool call name changed")
			}
			call.ID = cmp.Or(part.ID, call.ID)
			call.Name = cmp.Or(part.Function.Name, call.Name)
			args := part.Function.Arguments
			call.Arguments = append(call.Arguments, args...)
			calls[i] = call
			if call.ID == "" || call.Name == "" {
				continue
			}
			if !started {
				if !emit(ToolCallStart{Index: i, ID: call.ID, Name: call.Name}) {
					return nil
				}
				// Include arguments received before the ID or name.
				args = string(call.Arguments)
			}
			if args != "" && !emit(ToolCallDelta{Index: i, Delta: args}) {
				return nil
			}
		}
		switch choice.Finish {
		case "":
			continue
		case "stop":
			final.StopReason = StopNormal
			continue
		case "length":
			final.StopReason = StopLength
			continue
		case "tool_calls":
			if len(calls) == 0 {
				return errors.New("missing tool calls")
			}
			final.StopReason = StopToolUse
		default:
			return errors.New("unsupported chat finish reason")
		}
		seen := make(map[string]bool)
		indices := slices.Sorted(maps.Keys(calls))
		for _, i := range indices {
			call := calls[i]
			if err := call.Validate(); err != nil {
				return fmt.Errorf("tool call %d: %w", i, err)
			}
			if seen[call.ID] {
				return errors.New("duplicate tool call ID")
			}
			seen[call.ID] = true
		}
		for _, i := range indices {
			if !emit(ToolCallEnd{Index: i, Call: calls[i]}) {
				return nil
			}
		}
	}
	return io.ErrUnexpectedEOF
}

// frames joins consecutive data lines and ignores SSE comments and metadata.
func frames(r io.Reader) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		scanner := bufio.NewScanner(r)
		scanner.Buffer(nil, 16<<20)
		var lines []string
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if len(lines) > 0 && !yield(strings.Join(lines, "\n"), nil) {
					return
				}
				lines = nil
			} else if value, ok := strings.CutPrefix(line, "data:"); ok {
				lines = append(lines, strings.TrimPrefix(value, " "))
			}
		}
		if err := scanner.Err(); err != nil {
			yield("", err)
		} else if len(lines) > 0 {
			yield(strings.Join(lines, "\n"), nil)
		}
	}
}
