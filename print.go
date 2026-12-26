package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"strings"

	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
	"github.com/argobell/tovi/coding/session"
)

func newSession(config coding.Config) (*coding.AgentSession, error) {
	return coding.NewAgentSession(config)
}

func readInput(ctx context.Context, in io.Reader) (string, error) {
	var data []byte
	var err error
	done := make(chan struct{})
	go func() {
		data, err = io.ReadAll(in)
		close(done)
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-done:
		return strings.TrimRight(string(data), "\r\n"), err
	}
}

func runPrint(ctx context.Context, config coding.Config, prompt, mode string, out io.Writer) error {
	s, err := newSession(config)
	if err != nil {
		return err
	}
	var writeErr error
	if mode == "json" {
		write := func(data []byte, err error) error {
			if err != nil {
				return err
			}
			_, err = out.Write(append(data, '\n'))
			return err
		}
		header := struct {
			Type string `json:"type"`
			session.Header
		}{"session", s.Header()}
		if err := write(json.Marshal(header)); err != nil {
			return err
		}
		unsubscribe := s.Subscribe(func(event coding.Event) {
			if writeErr != nil {
				return
			}
			if writeErr = write(coding.MarshalEvent(event)); writeErr != nil {
				s.Abort()
			}
		})
		defer unsubscribe()
	}
	reply, err := s.Prompt(ctx, ai.Text(prompt))
	if writeErr != nil {
		return writeErr
	}
	if err != nil {
		return err
	}
	if mode == "text" {
		text := reply.Text()
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		if _, err := io.WriteString(out, text); err != nil {
			return err
		}
	}
	if reply.StopReason == ai.StopLength {
		return errors.New("response truncated at the model's output limit")
	}
	return nil
}
