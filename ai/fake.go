package ai

import (
	"context"
	"errors"
	"iter"
)

// FakeProvider replays one script per request in sequential tests.
type FakeProvider struct {
	Responses []FakeResponse
	Calls     []Request
}

type FakeResponse struct {
	Events []StreamEvent
	Err    error
}

func (p *FakeProvider) Stream(ctx context.Context, r Request) iter.Seq2[StreamEvent, error] {
	return func(yield func(StreamEvent, error) bool) {
		if err := ctx.Err(); err != nil {
			yield(nil, err)
			return
		}
		p.Calls = append(p.Calls, r)
		if len(p.Responses) == 0 {
			yield(nil, errors.New("fake provider: no response left"))
			return
		}
		response := p.Responses[0]
		p.Responses = p.Responses[1:]
		for _, event := range response.Events {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			if !yield(event, nil) {
				return
			}
		}
		if response.Err != nil {
			yield(nil, response.Err)
		}
	}
}
