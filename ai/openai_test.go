package ai

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func localProvider(t *testing.T, h http.HandlerFunc) *OpenAI {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	return NewOpenAI(OpenAIConfig{APIKey: "test-secret", BaseURL: server.URL + "/v1/"}, server.Client())
}

func prompt() Request {
	return Request{Model: Model{ID: "demo"}, Messages: []Message{NewUserMessage(TextContent{Text: "hello"})}}
}

func TestChatStream(t *testing.T) {
	p := localProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-secret" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected request")
		}
		var body map[string]jsontext.Value
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			t.Error(err)
			return
		}
		if string(body["stream"]) != "true" || string(body["stream_options"]) != `{"include_usage":true}` || string(body["model"]) != `"demo"` {
			t.Errorf("request %s", body)
		}
		fmt.Fprint(w, ": ping\r\n\r\ndata: {\"choices\":\r\ndata: [{\"delta\":{\"reasoning_content\":\"plan\"}}]}\r\n\r\n")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"hi"}}]}

data: {"choices":[{"delta":{"content":"!"},"finish_reason":"stop"}]}

data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12,"prompt_tokens_details":{"cached_tokens":3}}}

data: [DONE]

`)
	})
	got, err := collect(t.Context(), p, prompt())
	if err != nil || len(got) != 5 {
		t.Fatalf("got %#v, %v", got, err)
	}
	m := got[0].(Start).Partial
	if "http://"+m.Provider+"/v1" != p.config.BaseURL {
		t.Fatalf("missing endpoint identity: %#v", m)
	}
	want := AssistantMessage{Model: "demo", Provider: m.Provider, Timestamp: m.Timestamp, StopReason: StopNormal,
		Content: Blocks[AssistantContent]{ThinkingContent{Thinking: "plan", ThinkingSignature: "reasoning_content"}, TextContent{Text: "hi!"}},
		Usage:   &Usage{Input: 10, Output: 2, Total: 12, CacheRead: 3}}
	if m.Timestamp == 0 || !reflect.DeepEqual(*m, want) || !reflect.DeepEqual(got, []StreamEvent{
		Start{Partial: m}, ThinkingDelta{Partial: m, Delta: "plan", ThinkingSignature: "reasoning_content"}, TextDelta{Partial: m, Delta: "hi"},
		TextDelta{Partial: m, Delta: "!"}, Done{Message: want},
	}) {
		t.Fatalf("unexpected stream: %#v", got)
	}
}

func TestParallelCalls(t *testing.T) {
	p := localProvider(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"read","arguments":"{\"n\":"}},{"index":1,"id":"b","function":{"name":"list","arguments":"{"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"}"}},{"index":0,"function":{"arguments":"9007199254740993}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`)
	})
	got, err := collect(t.Context(), p, prompt())
	if err != nil || len(got) != 10 {
		t.Fatalf("%#v, %v", got, err)
	}
	m := got[0].(Start).Partial
	if got[1] != (ToolCallStart{Partial: m, Index: 0, ID: "a", Name: "read"}) || got[5] != (ToolCallDelta{Partial: m, Index: 1, Delta: "}"}) {
		t.Fatalf("deltas: %#v", got)
	}
	first := got[7].(ToolCallEnd)
	second := got[8].(ToolCallEnd)
	if first.Partial != m || second.Partial != m || !reflect.DeepEqual(got[9].(Done).Message.ToolCalls(), []ToolCall{first.Call, second.Call}) {
		t.Fatalf("unexpected calls: %#v", got)
	}
	if first.Call.ID != "a" || string(first.Call.Arguments) != `{"n":9007199254740993}` || second.Call.ID != "b" || string(second.Call.Arguments) != "{}" || got[9].(Done).Message.StopReason != StopToolUse {
		t.Fatalf("%#v", got)
	}
}

func TestStreamErrors(t *testing.T) {
	for _, code := range []int{401, 429, 500} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			p := localProvider(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "test-secret", code) })
			_, err := collect(t.Context(), p, prompt())
			if err == nil || !strings.Contains(err.Error(), fmt.Sprint(code)) || strings.Contains(err.Error(), "test-secret") {
				t.Fatalf("error %v", err)
			}
		})
	}
	for _, body := range []string{
		"data: {",
		`data: {"error":{"message":"test-secret"}}`,
		`data: {"choices":[{"delta":{"content":"truncated"}}]}`,
		`data: {"choices":[{"finish_reason":"stop"}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c","function":{"name":"read","arguments":"{"}}]},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]",
		"data: [DONE]",
	} {
		p := localProvider(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body+"\n\n") })
		events, err := collect(t.Context(), p, prompt())
		if err == nil || strings.Contains(err.Error(), "test-secret") {
			t.Errorf("%s: %v", body, err)
		}
		for _, e := range events {
			if _, ok := e.(Done); ok {
				t.Fatalf("done on failure: %v", events)
			}
		}
	}
}

func TestReleaseStream(t *testing.T) {
	for _, mode := range []string{"cancel", "break", "cancel-and-break"} {
		t.Run(mode, func(t *testing.T) {
			closed := make(chan struct{})
			p := localProvider(t, func(w http.ResponseWriter, r *http.Request) {
				defer close(closed)
				fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"first"}}]}`+"\n\n")
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
				case <-time.After(3 * time.Second):
					t.Error("request still open")
				}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var got error
			var live *AssistantMessage
			for e, err := range p.Stream(ctx, prompt()) {
				if err != nil {
					got = err
					break
				}
				if delta, ok := e.(TextDelta); ok {
					live = delta.Partial
					if mode == "cancel-and-break" {
						cancel()
						break
					}
					if mode == "break" {
						break
					}
					cancel()
				}
			}
			if live == nil || live.Text() != "first" || live.StopReason != StopAborted {
				t.Fatalf("abandoned response: %+v", live)
			}
			if mode == "cancel" && !errors.Is(got, context.Canceled) {
				t.Fatalf("error=%v", got)
			}
			select {
			case <-closed:
			case <-time.After(2 * time.Second):
				t.Fatal("stream not released")
			}
		})
	}
}

func TestChatHistory(t *testing.T) {
	req := prompt()
	req.System = "help"
	req.Tools = []Tool{{Name: "read", Description: "Read file", Parameters: jsontext.Value(`{"type":"object"}`)}}
	image := ImageContent{Data: "YWJj", MIMEType: "image/png"}
	call := ToolCall{ID: "a", Name: "read", Arguments: jsontext.Value(`{"n":9007199254740993}`)}
	second := call
	second.ID = "b"
	reply := NewAssistantMessage(ThinkingContent{Thinking: "private"}, call, second)
	reply.StopReason = StopToolUse
	req.Messages = []Message{
		NewUserMessage(TextContent{Text: "look"}, image), &reply,
		NewToolResultMessage("a", "read", TextContent{Text: "found"}, image),
		NewToolResultMessage("b", "read", TextContent{Text: "second"}, ImageContent{Data: "ZA==", MIMEType: "image/jpeg"}),
	}
	for _, vision := range []bool{true, false} {
		req.Model.SupportsImages = vision
		data, err := buildChatPayload(req)
		if err != nil {
			t.Fatal(err)
		}
		var request struct {
			Messages []chatMessage `json:"messages"`
			Tools    []struct {
				Function Tool `json:"function"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(data, &request); err != nil {
			t.Fatal(err)
		}
		m := request.Messages
		if len(m) != 6 || m[0].Role != "system" || m[1].Role != "user" || m[2].Role != "assistant" ||
			m[3].Role != "tool" || m[3].ToolCallID != "a" || m[3].Content != "found" ||
			m[4].Role != "tool" || m[4].ToolCallID != "b" || m[5].Role != "user" {
			t.Fatalf("unexpected history: %s", data)
		}
		if len(m[2].ToolCalls) != 2 || m[2].ToolCalls[0].Function.Arguments != string(call.Arguments) ||
			len(request.Tools) != 1 || !reflect.DeepEqual(request.Tools[0].Function, req.Tools[0]) {
			t.Fatalf("unexpected tools: %s", data)
		}
		if strings.Contains(string(data), "private") {
			t.Error("exposed thinking")
		}
		if vision {
			checkJSON(t, m[1].Content, `[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,YWJj"}}]`)
			checkJSON(t, m[5].Content, `[{"type":"text","text":"Image from tool call a"},{"type":"image_url","image_url":{"url":"data:image/png;base64,YWJj"}},{"type":"text","text":"Image from tool call b"},{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,ZA=="}}]`)
		} else if strings.Contains(string(data), "base64") || strings.Count(string(data), "image omitted") != 3 {
			t.Errorf("unexpected fallback: %s", data)
		}
	}
}

func TestThinkingReplay(t *testing.T) {
	reply := NewAssistantMessage(
		ThinkingContent{Thinking: "first ", ThinkingSignature: "reasoning_content"},
		TextContent{Text: "visible"},
		&ThinkingContent{Thinking: "second", ThinkingSignature: "reasoning_content"},
		ThinkingContent{Thinking: "a", ThinkingSignature: "reasoning"},
		ThinkingContent{Thinking: "b", ThinkingSignature: "thinking"},
		ThinkingContent{Thinking: "private", ThinkingSignature: "thinking", Redacted: true},
		ThinkingContent{Thinking: "unsigned"},
		ThinkingContent{Thinking: "unknown", ThinkingSignature: "role"},
	)
	const visible = `{"role":"assistant","content":"visible"}`
	for _, test := range []struct {
		provider, model, targetProvider, want string
	}{
		{"test", "demo", "test", `{"role":"assistant","content":"visible","reasoning_content":"first second","reasoning":"a","thinking":"b"}`},
		{"other", "demo", "test", visible},
		{"test", "other", "test", visible},
		{"", "demo", "", visible},
		{"test", "", "test", visible},
	} {
		reply.Provider, reply.Model = test.provider, test.model
		req := Request{Model: Model{Provider: test.targetProvider, ID: "demo"}, Messages: []Message{reply}}
		data, err := buildChatPayload(req)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Messages []jsontext.Value `json:"messages"`
		}
		if err := json.Unmarshal(data, &body); err != nil {
			t.Fatal(err)
		}
		checkJSON(t, body.Messages[0], test.want)
	}
}

func TestThinkingToolRoundTrip(t *testing.T) {
	history := make(chan []jsontext.Value, 1)
	p := localProvider(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []jsontext.Value `json:"messages"`
		}
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			t.Error(err)
			return
		}
		if len(body.Messages) == 1 {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"reasoning_content":"check\n","reasoning":"ignored","thinking":"ignored"}}]}

data: {"choices":[{"delta":{"reasoning_content":"","reasoning":"b","thinking":"ignored"}}]}

data: {"choices":[{"delta":{"reasoning":" c"}}]}

data: {"choices":[{"delta":{"thinking":"d","content":"answer","tool_calls":[{"index":0,"id":"c1","function":{"name":"lookup","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`)
			return
		}
		history <- body.Messages
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"found"},"finish_reason":"stop"}]}

data: [DONE]

`)
	})
	req := prompt()
	req.Tools = []Tool{{Name: "lookup", Description: "Look up a value", Parameters: jsontext.Value(`{"type":"object"}`)}}
	first, err := collect(t.Context(), p, req)
	if err != nil || len(first) != 10 {
		t.Fatalf("first reply: %v, %v", first, err)
	}
	reply := first[len(first)-1].(Done).Message
	call := ToolCall{ID: "c1", Name: "lookup", Arguments: jsontext.Value("{}")}
	want := Blocks[AssistantContent]{
		ThinkingContent{Thinking: "check\n", ThinkingSignature: "reasoning_content"},
		ThinkingContent{Thinking: "b c", ThinkingSignature: "reasoning"},
		ThinkingContent{Thinking: "d", ThinkingSignature: "thinking"},
		TextContent{Text: "answer"}, call,
	}
	if !reflect.DeepEqual(reply.Content, want) {
		t.Fatalf("content = %#v", reply.Content)
	}
	data, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := DecodeMessage(data)
	if err != nil || !reflect.DeepEqual(saved, reply) {
		t.Fatalf("restored reply: %#v, %v", saved, err)
	}
	req.Messages = append(req.Messages, saved, NewToolResultMessage(call.ID, call.Name, TextContent{Text: "found"}))
	second, err := collect(t.Context(), p, req)
	if err != nil || len(second) != 3 || second[2].(Done).Message.Text() != "found" {
		t.Fatalf("second reply: %v, %v", second, err)
	}
	messages := <-history
	if len(messages) != 3 {
		t.Fatalf("unexpected history: %s", messages)
	}
	checkJSON(t, messages[1], `{
        "role":"assistant", "content":"answer",
        "reasoning_content":"check\n", "reasoning":"b c", "thinking":"d",
        "tool_calls":[{"type":"function","id":"c1","function":{"name":"lookup","arguments":"{}"}}]
    }`)
	checkJSON(t, messages[2], `{"role":"tool","tool_call_id":"c1","content":"found"}`)
}

func TestLateToolMetadata(t *testing.T) {
	const stream = `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"re","arguments":"{"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"read","arguments":"}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]`
	var got []StreamEvent
	builder := newAssistantMessageBuilder(Model{})
	err := readChatStream(strings.NewReader(stream), builder, func(e StreamEvent) bool { got = append(got, e); return true })
	m := &builder.message
	call := ToolCall{ID: "a", Name: "read", Arguments: jsontext.Value("{}")}
	want := []StreamEvent{
		ToolCallStart{Partial: m, Index: 0, ID: "a", Name: "read"},
		ToolCallDelta{Partial: m, Index: 0, Delta: "{}"},
		ToolCallEnd{Partial: m, Index: 0, Call: call},
		Done{Message: AssistantMessage{Content: Blocks[AssistantContent]{call}, Timestamp: m.Timestamp, StopReason: StopToolUse}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestStreamBoundaries(t *testing.T) {
	for _, test := range []struct {
		name, frame string
		reason      StopReason
	}{
		{"length", `{"choices":[{"finish_reason":"length"}]}`, StopLength},
		{"partial length", `{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read","arguments":"{"}}]},"finish_reason":"length"}]}`, StopLength},
		{"complete length", `{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read","arguments":"{}"}}]},"finish_reason":"length"}]}`, StopLength},
		{"normal stop", `{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"read","arguments":"{}"}}]},"finish_reason":"stop"}]}`, StopNormal},
		{"bad finish", `{"choices":[{"finish_reason":"bad"}]}`, ""},
		{"no calls", `{"choices":[{"finish_reason":"tool_calls"}]}`, ""},
		{"renamed call", `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"read"}},{"index":0,"function":{"name":"write","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`, ""},
		{"negative index", `{"choices":[{"delta":{"tool_calls":[{"index":-1}]}}]}`, ""},
		{"duplicate calls", `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"x","arguments":"{}"}},{"index":1,"id":"a","function":{"name":"x","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			var done StopReason
			err := readChatStream(strings.NewReader("data: "+test.frame+"\n\ndata: [DONE]"), newAssistantMessageBuilder(Model{}), func(e StreamEvent) bool {
				if _, ok := e.(ToolCallEnd); ok {
					t.Error("unexpected completed tool call")
				}
				if d, ok := e.(Done); ok {
					done = d.Message.StopReason
				}
				return true
			})
			if done != test.reason || (err == nil) != (test.reason != "") {
				t.Fatalf("reason=%q error=%v", done, err)
			}
		})
	}
}

func TestCancelSameFrame(t *testing.T) {
	p := localProvider(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `data: {"choices":[{"delta":{"reasoning":"first","content":"second"},"finish_reason":"stop"}]}

data: [DONE]

`)
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var got error
	var live *AssistantMessage
	for e, err := range p.Stream(ctx, prompt()) {
		if err != nil {
			got = err
			break
		}
		if thought, ok := e.(ThinkingDelta); ok {
			live = thought.Partial
			cancel()
		}
		if _, ok := e.(TextDelta); ok {
			t.Fatal("received text after cancellation")
		}
	}
	if live == nil || live.Text() != "" || live.StopReason != StopAborted {
		t.Fatalf("unexpected partial after cancellation: %#v", live)
	}
	if !errors.Is(got, context.Canceled) {
		t.Fatalf("got %v", got)
	}
}

func TestChatInterruptedHistory(t *testing.T) {
	p := localProvider(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []chatMessage `json:"messages"`
		}
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			t.Error(err)
			return
		}
		m := body.Messages
		if len(m) != 7 || m[0].Role != "user" || m[1].ReasoningContent != "check" ||
			m[2].ToolCallID != "b" || m[2].Content != "found" || m[3].ToolCallID != "a" ||
			m[4].Role != "user" || m[5].Role != "assistant" || m[6].ToolCallID != "b" {
			t.Errorf("unexpected history: %+v", m)
		}
		fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`)
	})
	a := ToolCall{ID: "a", Name: "read", Arguments: jsontext.Value(`{}`)}
	b := a
	b.ID = "b"
	first := NewAssistantMessage(ThinkingContent{Thinking: "check", ThinkingSignature: "reasoning_content"}, a, b)
	first.Provider, first.Model, first.StopReason = "test", "demo", StopToolUse
	result := NewToolResultMessage("b", "read", Text("found"))
	failed := NewAssistantMessage(a)
	failed.StopReason = StopError
	aborted := NewAssistantMessage(Text("partial"))
	aborted.StopReason = StopAborted
	req := prompt()
	req.Model.Provider = "test"
	req.Messages = append(req.Messages, &first, &result, failed, &aborted, NewUserMessage(Text("again")), NewAssistantMessage(b))
	before, err := json.Marshal(req.Messages)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := collect(t.Context(), p, req); err != nil {
		t.Fatal(err)
	}
	checkJSON(t, req.Messages, string(before))
}

func TestInvalidRequest(t *testing.T) {
	for _, reason := range []StopReason{StopPending, "unknown"} {
		req := prompt()
		req.Messages = append(req.Messages, AssistantMessage{StopReason: reason})
		if _, err := buildChatPayload(req); err == nil {
			t.Errorf("accepted %q response in history", reason)
		}
	}
	for _, r := range []Request{{}, {Model: Model{ID: "demo"}, Messages: []Message{nil}}, {Model: Model{ID: "demo"}, Tools: []Tool{{}}}} {
		if _, err := buildChatPayload(r); err == nil {
			t.Errorf("accepted invalid request %v", r)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, p := range []Provider{NewOpenAI(OpenAIConfig{}, nil), &FakeProvider{}} {
		events, err := collect(ctx, p, prompt())
		if !errors.Is(err, context.Canceled) || len(events) > 0 {
			t.Fatalf("got %v %v", events, err)
		}
	}
}

func TestChatInterrupted(t *testing.T) {
	p := localProvider(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"part\"}}]}\n\n")
	})
	events, err := collect(t.Context(), p, prompt())
	if err == nil || len(events) != 2 {
		t.Fatalf("truncated stream: %v, %v", events, err)
	}
	live := events[0].(Start).Partial
	if live.StopReason != StopError || live.Text() != "part" || live.ErrorMessage != err.Error() {
		t.Fatalf("lost partial: %+v", live)
	}
}
