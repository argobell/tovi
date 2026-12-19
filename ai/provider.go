package ai

import (
	"context"
	"iter"
)

// Provider streams a single model response. An error ends the stream without Done.
type Provider interface {
	Stream(context.Context, Request) iter.Seq2[StreamEvent, error]
}

type Request struct {
	Model    Model
	System   string
	Messages []Message
	Tools    []Tool
}
