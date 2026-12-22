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
	"net/url"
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
	if r.Model.Provider == "" {
		if endpoint, err := url.Parse(p.config.BaseURL); err == nil {
			r.Model.Provider = endpoint.Host
		}
	}
	return streamResponse(ctx, r.Model, func(builder *assistantMessageBuilder, emit func(StreamEvent) bool) error {
		if p.config.APIKey == "" {
			return errors.New("missing OpenAI API key")
		}
		body, err := buildChatPayload(r)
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
		if !emit(Start{Partial: &builder.message}) {
			return nil
		}
		return readChatStream(resp.Body, builder, emit)
	})
}

type chatMessage struct {
	chatReasoningFields
	Role       string         `json:"role"`
	Content    any            `json:"content"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type chatReasoningFields struct {
	ReasoningContent string `json:"reasoning_content,omitempty"`
	Reasoning        string `json:"reasoning,omitempty"`
	Thinking         string `json:"thinking,omitempty"`
}

// Some endpoints send the same fragment under multiple field names.
func (t chatReasoningFields) thinkingDelta() (delta, signature string) {
	switch {
	case t.ReasoningContent != "":
		return t.ReasoningContent, "reasoning_content"
	case t.Reasoning != "":
		return t.Reasoning, "reasoning"
	case t.Thinking != "":
		return t.Thinking, "thinking"
	}
	return "", ""
}

func (t *chatReasoningFields) replayThinking(m AssistantMessage, model Model) {
	if m.Provider == "" || m.Provider != model.Provider || m.Model != model.ID {
		return
	}
	for _, block := range m.Content {
		b, ok := valueAs[ThinkingContent](block)
		if !ok || b.Redacted {
			continue
		}
		switch b.ThinkingSignature {
		case "reasoning_content":
			t.ReasoningContent += b.Thinking
		case "reasoning":
			t.Reasoning += b.Thinking
		case "thinking":
			t.Thinking += b.Thinking
		}
	}
}

type chatToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function chatFunctionCall `json:"function"`
}
type chatFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

func buildChatPayload(r Request) ([]byte, error) {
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
			parts, err := convertUserContent(m.Content, r.Model.SupportsImages)
			if err != nil {
				return nil, err
			}
			out.Content = parts
		} else if m, ok := valueAs[AssistantMessage](msg); ok {
			flush()
			if err := m.validate(); err != nil {
				return nil, err
			}
			if !m.StopReason.complete() {
				return nil, errors.New("cannot send an incomplete assistant message")
			}
			out.Role = "assistant"
			out.Content = m.Text()
			out.replayThinking(m, r.Model)
			for _, c := range m.ToolCalls() {
				if err := c.Validate(); err != nil {
					return nil, err
				}
				out.ToolCalls = append(out.ToolCalls, chatToolCall{ID: c.ID, Type: "function", Function: chatFunctionCall{c.Name, string(c.Arguments)}})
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

func convertUserContent(blocks Blocks[UserContent], vision bool) ([]any, error) {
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

type chatToolCallDelta struct {
	Index    int              `json:"index"`
	ID       string           `json:"id"`
	Function chatFunctionCall `json:"function"`
}

type chatCompletionChunk struct {
	Error   *struct{} `json:"error"`
	Choices []struct {
		Index        int    `json:"index"`
		FinishReason string `json:"finish_reason"`
		Delta        struct {
			chatReasoningFields
			Content   string              `json:"content"`
			ToolCalls []chatToolCallDelta `json:"tool_calls"`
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

// readChatStream consumes SSE frames until the terminal marker. The usage-only
// frame can arrive after finish_reason, so delay Done until then.
func readChatStream(body io.Reader, b *assistantMessageBuilder, emit func(StreamEvent) bool) error {
	var reason StopReason
	var usage *Usage
	calls := make(chatToolCalls)
	for data, err := range sseFrames(body) {
		if err != nil {
			return err
		}
		if data == "[DONE]" {
			if reason == "" {
				return io.ErrUnexpectedEOF
			}
			emit(b.finish(reason, usage))
			return nil
		}
		var chunk chatCompletionChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return errors.New("invalid chat stream JSON")
		}
		if chunk.Error != nil {
			return errors.New("provider reported a stream error")
		}
		if u := chunk.Usage; u != nil {
			usage = &Usage{Input: u.Input, Output: u.Output, CacheRead: u.Details.Cached, Total: u.Total}
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if reason != "" || choice.Index != 0 || len(chunk.Choices) != 1 {
			return errors.New("unexpected chat choice")
		}
		delta := choice.Delta
		if thought, signature := delta.thinkingDelta(); thought != "" && !emit(b.appendThinking(thought, signature)) {
			return nil
		}
		if delta.Content != "" && !emit(b.appendText(delta.Content)) {
			return nil
		}
		for _, part := range delta.ToolCalls {
			start, args, err := calls.addDelta(part)
			if err != nil {
				return err
			}
			if start {
				call := calls[part.Index]
				if !emit(ToolCallStart{Partial: &b.message, Index: part.Index, ID: call.ID, Name: call.Name}) {
					return nil
				}
			}
			if args != "" && !emit(ToolCallDelta{Partial: &b.message, Index: part.Index, Delta: args}) {
				return nil
			}
		}
		switch choice.FinishReason {
		case "":
			continue
		case "stop":
			reason = StopNormal
			continue
		case "length":
			reason = StopLength
			continue
		case "tool_calls":
			if len(calls) == 0 {
				return errors.New("missing tool calls")
			}
			reason = StopToolUse
		default:
			return errors.New("unsupported chat finish reason")
		}
		indices := slices.Sorted(maps.Keys(calls))
		if err := calls.validate(indices); err != nil {
			return err
		}
		for _, i := range indices {
			if !emit(b.appendToolCall(i, calls[i])) {
				return nil
			}
		}
	}
	return io.ErrUnexpectedEOF
}

// Chat Completions identifies interleaved calls by index, even before IDs arrive.
type chatToolCalls map[int]ToolCall

func (calls chatToolCalls) addDelta(part chatToolCallDelta) (start bool, arguments string, err error) {
	i := part.Index
	if i < 0 {
		return false, "", errors.New("invalid tool call index")
	}
	call := calls[i]
	if call.ID != "" && part.ID != "" && call.ID != part.ID {
		return false, "", errors.New("tool call ID changed")
	}
	started := call.ID != "" && call.Name != ""
	if started && part.Function.Name != "" && call.Name != part.Function.Name {
		return false, "", errors.New("tool call name changed")
	}
	call.ID = cmp.Or(part.ID, call.ID)
	call.Name = cmp.Or(part.Function.Name, call.Name)
	args := part.Function.Arguments
	call.Arguments = append(call.Arguments, args...)
	calls[i] = call
	if call.ID == "" || call.Name == "" {
		return false, "", nil
	}
	if !started {
		// Include arguments received before the ID or name.
		args = string(call.Arguments)
	}
	return !started, args, nil
}

func (calls chatToolCalls) validate(indices []int) error {
	seen := make(map[string]bool)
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
	return nil
}

// sseFrames joins consecutive data lines and ignores SSE comments and metadata.
func sseFrames(r io.Reader) iter.Seq2[string, error] {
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
