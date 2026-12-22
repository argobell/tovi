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
		if _, ok := e.(Start); !ok {
			t.Fatalf("event after cancellation: %v", e)
		}
		cancel()
	}
	if !errors.Is(got, context.Canceled) {
		t.Fatalf("error = %v", got)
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

func TestOpenAIConfig(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	if _, err := OpenAIConfigFromEnv(); err == nil {
		t.Fatal("missing key accepted")
	}
	t.Setenv("OPENAI_API_KEY", "test")
	t.Setenv("OPENAI_BASE_URL", "")
	cfg, err := OpenAIConfigFromEnv()
	if err != nil || cfg.BaseURL != "https://api.openai.com/v1" || cfg.APIKey != "test" {
		t.Fatalf("default config: %v", err)
	}
	t.Setenv("OPENAI_BASE_URL", "http://localhost:1234/v1/")
	cfg, err = OpenAIConfigFromEnv()
	if err != nil || cfg.BaseURL != "http://localhost:1234/v1" {
		t.Fatalf("custom endpoint: %v", err)
	}
}

func TestLiveResponse(t *testing.T) {
	p := &FakeProvider{Responses: []FakeResponse{{Events: []StreamEvent{
		Start{}, TextDelta{Delta: "a"}, TextDelta{Delta: "b"},
		ThinkingDelta{Delta: "c"}, ThinkingDelta{Delta: "d"}, TextDelta{Delta: "e"},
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
			if e.Partial != live {
				t.Fatal("thinking lost live message")
			}
		case Done:
			want := Blocks[AssistantContent]{TextContent{Text: "ab"}, ThinkingContent{Thinking: "cd"}, TextContent{Text: "e"}}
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
