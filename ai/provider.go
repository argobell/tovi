package ai

import (
	"context"
	"iter"
)

type Provider interface {
	Stream(context.Context, Request) iter.Seq2[StreamEvent, error]
}

type Request struct {
	Model    Model
	System   string
	Messages []Message
	Tools    []Tool
}
