package ai

import (
	"context"
	"encoding/json/v2"
	"errors"
	"reflect"
	"testing"
)

func collect(ctx context.Context, p Provider, r Request) ([]StreamEvent, error) {
	var events []StreamEvent
	for e, err := range p.Stream(ctx, r) {
		if err != nil {
			return events, err
		}
		events = append(events, e)
	}
	return events, nil
}

func TestFakeProvider(t *testing.T) {
	fault := errors.New("offline")
	p := &FakeProvider{Responses: []FakeResponse{
		{Events: []StreamEvent{Start{}, TextDelta{Delta: "hi"}, Done{Message: AssistantMessage{StopReason: StopNormal}}}},
		{Events: []StreamEvent{Start{}}, Err: fault},
	}}
	req := Request{Model: Model{ID: "test"}, System: "instructions"}
	events, err := collect(t.Context(), p, req)
	if err != nil || len(events) != 3 || events[1].(TextDelta).Delta != "hi" {
		t.Fatalf("%v %v", events, err)
	}
	events, err = collect(t.Context(), p, Request{})
	if !errors.Is(err, fault) || len(events) != 1 || len(p.Calls) != 2 || p.Calls[0].System != "instructions" {
		t.Fatalf("%v %v %v", events, err, p.Calls)
	}
	if _, err := collect(t.Context(), p, req); err == nil {
		t.Fatal("empty script succeeded")
	}
}

func TestFakeCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := &FakeProvider{Responses: []FakeResponse{{Events: []StreamEvent{Start{}, Done{Message: AssistantMessage{StopReason: StopNormal}}}}}}
	var got error
	for e, err := range p.Stream(ctx, Request{}) {
		if err != nil {
			got = err
			break
		}
		if start, ok := e.(Start); !ok || start.Partial.StopReason != StopPending {
			t.Fatalf("event after cancellation: %v", e)
		}
		cancel()
	}
	if !errors.Is(got, context.Canceled) {
		t.Fatalf("error = %v", got)
	}
}

func TestFakeHistory(t *testing.T) {
	p := &FakeProvider{Responses: []FakeResponse{{Events: []StreamEvent{Start{}, Done{}}}}}
	call := ToolCall{ID: "a", Name: "read", Arguments: []byte(`{}`)}
	req := Request{Messages: []Message{
		NewAssistantMessage(call),
		AssistantMessage{StopReason: StopAborted},
		NewUserMessage(Text("next")),
	}}
	if _, err := collect(t.Context(), p, req); err != nil {
		t.Fatal(err)
	}
	messages := p.Calls[0].Messages
	result, ok := messages[1].(ToolResultMessage)
	if !ok || !result.IsError || result.ToolCallID != call.ID || result.ToolName != call.Name || result.Text() == "" {
		t.Fatalf("missing error result: %+v", messages)
	}
}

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

func TestConfigFromEnv(t *testing.T) {
	for _, tt := range []struct {
		prefix, endpoint string
		load             func() (OpenAIConfig, error)
	}{
		{"OPENAI", "https://api.openai.com/v1", OpenAIConfigFromEnv},
		{"DEEPSEEK", "https://api.deepseek.com", DeepSeekConfigFromEnv},
	} {
		t.Setenv(tt.prefix+"_API_KEY", "")
		if _, err := tt.load(); err == nil {
			t.Errorf("%s accepted a missing key", tt.prefix)
		}
		t.Setenv(tt.prefix+"_API_KEY", "test")
		t.Setenv(tt.prefix+"_BASE_URL", "")
		cfg, err := tt.load()
		if err != nil || cfg.BaseURL != tt.endpoint || cfg.APIKey != "test" {
			t.Errorf("%s default config: %v", tt.prefix, err)
		}
		t.Setenv(tt.prefix+"_BASE_URL", "http://localhost:1234/v1/")
		cfg, err = tt.load()
		if err != nil || cfg.BaseURL != "http://localhost:1234/v1" {
			t.Errorf("%s custom endpoint: %v", tt.prefix, err)
		}
	}
}

func TestLiveResponse(t *testing.T) {
	p := &FakeProvider{Responses: []FakeResponse{{Events: []StreamEvent{
		Start{}, TextDelta{Delta: "a"}, TextDelta{Delta: "b"},
		ThinkingDelta{Delta: "c", ThinkingSignature: "reasoning"},
		ThinkingDelta{Delta: "d", ThinkingSignature: "reasoning"}, TextDelta{Delta: "e"},
		Done{Message: AssistantMessage{StopReason: StopLength}},
	}}}}
	req := Request{Model: Model{ID: "test", Provider: "fake"}}
	var live *AssistantMessage
	var seen []string
	for event, err := range p.Stream(t.Context(), req) {
		if err != nil {
			t.Fatal(err)
		}
		switch e := event.(type) {
		case Start:
			live = e.Partial
		case TextDelta:
			if e.Partial != live {
				t.Fatal("text lost live message")
			}
		case ThinkingDelta:
			if e.Partial != live || live.Content[1].(ThinkingContent).ThinkingSignature != e.ThinkingSignature {
				t.Fatal("thinking update lost its signature or live message")
			}
		case Done:
			want := Blocks[AssistantContent]{
				TextContent{Text: "ab"},
				ThinkingContent{Thinking: "cd", ThinkingSignature: "reasoning"},
				TextContent{Text: "e"},
			}
			if !reflect.DeepEqual(e.Message, *live) || !reflect.DeepEqual(e.Message.Content, want) ||
				e.Message.Provider != "fake" || e.Message.Model != "test" || e.Message.StopReason != StopLength {
				t.Fatalf("final message: %#v", e.Message)
			}
		}
		seen = append(seen, live.Text()+"/"+live.ThinkingText())
	}
	if !reflect.DeepEqual(seen, []string{"/", "a/", "ab/", "ab/c", "ab/cd", "abe/cd", "abe/cd"}) {
		t.Fatalf("updates: %v", seen)
	}
}

func TestInterruptedResponse(t *testing.T) {
	fault := errors.New("offline")
	for _, test := range []struct {
		err  error
		stop StopReason
	}{
		{fault, StopError}, {context.Canceled, StopAborted}, {context.DeadlineExceeded, StopAborted},
	} {
		p := &FakeProvider{Responses: []FakeResponse{{Events: []StreamEvent{Start{}, TextDelta{Delta: "part"}}, Err: test.err}}}
		var live *AssistantMessage
		var got error
		for e, err := range p.Stream(t.Context(), prompt()) {
			if err != nil {
				got = err
				break
			}
			if start, ok := e.(Start); ok {
				live = start.Partial
			}
			if live.StopReason != StopPending {
				t.Fatalf("live response: %+v", live)
			}
		}
		if !errors.Is(got, test.err) || live.StopReason != test.stop || live.Text() != "part" || live.ErrorMessage != test.err.Error() {
			t.Fatalf("interrupted: %+v, %v", live, got)
		}
	}
}

func TestFakeFinalMessage(t *testing.T) {
	m := NewAssistantMessage(TextContent{Text: "complete"})
	m.Provider, m.Model, m.Timestamp = "test", "demo", 42
	p := &FakeProvider{Responses: []FakeResponse{{Events: []StreamEvent{Start{}, Done{Message: m}}}}}
	events, err := collect(t.Context(), p, prompt())
	if err != nil || len(events) != 2 || !reflect.DeepEqual(*events[0].(Start).Partial, m) || !reflect.DeepEqual(events[1].(Done).Message, m) {
		t.Fatalf("lost scripted message: %#v, %v", events, err)
	}
}

func TestFakeScriptBoundaries(t *testing.T) {
	p := &FakeProvider{Responses: []FakeResponse{
		{Events: []StreamEvent{Start{}, TextDelta{Delta: "ok"}, Done{}, TextDelta{Delta: "extra"}}},
		{Events: []StreamEvent{Start{}}},
		{Events: []StreamEvent{Start{}, Done{Message: AssistantMessage{StopReason: StopError}}}},
	}}
	req := prompt()
	events, err := collect(t.Context(), p, req)
	if err != nil || len(events) != 3 || events[2].(Done).Message.Text() != "ok" {
		t.Fatalf("got %v, %v", events, err)
	}
	req.Messages[0] = NewUserMessage(TextContent{Text: "other"})
	if p.Calls[0].Messages[0].Text() != "hello" {
		t.Fatal("request history changed")
	}
	for range 2 {
		events, err = collect(t.Context(), p, req)
		if err == nil || len(events) != 1 || events[0].(Start).Partial.StopReason != StopError {
			t.Fatalf("got %v, %v", events, err)
		}
	}
}
