package ai

import (
	"context"
	"iter"
)

// Provider streams one response. After Start, failures update the live message
// before yielding the error. Only Done supplies a reply for the next request.
type Provider interface {
	Stream(context.Context, Request) iter.Seq2[StreamEvent, error]
}

type Request struct {
	Model    Model
	System   string
	Messages []Message
	Tools    []Tool
}
