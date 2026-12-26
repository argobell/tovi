package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding"
)

const maxRecordBytes = 16 << 20

type command struct {
	ID       *string
	Type     string
	Message  string
	Images   jsontext.Value
	parseErr error
}

type response struct {
	ID      *string `json:"id,omitzero"`
	Type    string  `json:"type"`
	Command string  `json:"command"`
	Success bool    `json:"success"`
	Data    any     `json:"data,omitzero"`
	Error   string  `json:"error,omitempty"`
}

func (c command) reply(data any, message string) response {
	return response{ID: c.ID, Type: "response", Command: c.Type, Success: message == "", Data: data, Error: message}
}

func parseCommand(line []byte) command {
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(line, &fields); err != nil {
		return command{parseErr: err}
	}
	c := command{}
	if value, ok := fields["id"]; ok {
		var id string
		if err := json.Unmarshal(value, &id); err != nil {
			c.parseErr = errors.New("id must be a string")
		} else {
			c.ID = &id
		}
	}
	if value, ok := fields["type"]; ok {
		if err := json.Unmarshal(value, &c.Type); err != nil {
			c.parseErr = errors.New("type must be a string")
		}
	}
	if value, ok := fields["message"]; ok {
		if err := json.Unmarshal(value, &c.Message); err != nil {
			c.parseErr = errors.New("message must be a string")
		}
	}
	c.Images = fields["images"]
	if c.Type == "" && c.parseErr == nil {
		c.parseErr = errors.New("command requires a string type")
	}
	return c
}

type commandRecord struct {
	command
	err error
}

func readCommands(ctx context.Context, reader *bufio.Reader, commands chan<- commandRecord) {
	defer close(commands)
	for {
		line, err := reader.ReadBytes('\n')
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			c := parseCommand(line)
			if len(line) > maxRecordBytes {
				c.parseErr = fmt.Errorf("RPC record exceeds %d bytes", maxRecordBytes)
			}
			select {
			case commands <- commandRecord{command: c}:
			case <-ctx.Done():
				return
			}
		}
		if err != nil {
			if err != io.EOF {
				select {
				case commands <- commandRecord{err: err}:
				case <-ctx.Done():
				}
			}
			return
		}
	}
}

type server struct {
	session *coding.AgentSession
	ctx     context.Context
	cancel  context.CancelCauseFunc
	out     io.Writer
	outMu   sync.Mutex
	done    <-chan error
}

func (s *server) write(data []byte, err error) error {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	if s.ctx.Err() != nil {
		return context.Cause(s.ctx)
	}
	if err == nil {
		_, err = s.out.Write(append(data, '\n'))
	}
	if err != nil {
		s.cancel(err)
	}
	return err
}

func (s *server) send(value any) error { return s.write(json.Marshal(value)) }

func (s *server) start(c command) error {
	if s.done != nil {
		return s.send(c.reply(nil, agent.ErrBusy.Error()))
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	s.done = done
	go func() {
		first := true
		unsubscribe := s.session.Subscribe(func(event coding.Event) {
			if first && s.send(c.reply(nil, "")) != nil {
				return
			}
			if s.write(coding.MarshalEvent(event)) != nil {
				return
			}
			if first {
				first = false
				select {
				case started <- struct{}{}:
				case <-s.ctx.Done():
				}
			}
		})
		var err error
		if c.Type == "continue" {
			_, err = s.session.Continue(s.ctx)
		} else {
			_, err = s.session.Prompt(s.ctx, ai.Text(c.Message))
		}
		unsubscribe()
		done <- err
	}()
	select {
	case <-started:
		return nil
	case err := <-done:
		s.done = nil
		if s.ctx.Err() != nil {
			return context.Cause(s.ctx)
		}
		return s.send(c.reply(nil, err.Error()))
	case <-s.ctx.Done():
		return context.Cause(s.ctx)
	}
}

func (s *server) handle(c command) error {
	if c.parseErr != nil {
		if c.Type == "" {
			c.Type = "parse"
		}
		return s.send(c.reply(nil, c.parseErr.Error()))
	}
	if c.Type == "prompt" || c.Type == "steer" || c.Type == "follow_up" {
		if c.Images != nil && string(c.Images) != "null" {
			return s.send(c.reply(nil, "image input is not supported"))
		}
		if strings.TrimSpace(c.Message) == "" {
			return s.send(c.reply(nil, "missing message"))
		}
	}
	switch c.Type {
	case "prompt", "continue":
		return s.start(c)
	case "steer":
		s.session.Steer(ai.Text(c.Message))
	case "follow_up":
		s.session.FollowUp(ai.Text(c.Message))
	case "clear_queue":
		s.session.ClearQueues()
	case "abort":
		s.session.Abort()
	case "get_state":
		state := s.session.State()
		data := struct {
			SessionID       string `json:"sessionId"`
			IsRunning       bool   `json:"isRunning"`
			MessageCount    int    `json:"messageCount"`
			PendingSteering int    `json:"pendingSteering"`
			PendingFollowUp int    `json:"pendingFollowUp"`
			ErrorMessage    string `json:"errorMessage,omitempty"`
		}{s.session.Header().ID, s.done != nil, len(state.Messages), state.PendingSteering, state.PendingFollowUp, state.ErrorMessage}
		return s.send(c.reply(data, ""))
	case "get_messages":
		return s.send(c.reply(struct {
			Messages []ai.Message `json:"messages"`
		}{s.session.State().Messages}, ""))
	default:
		return s.send(c.reply(nil, "unknown command"))
	}
	return s.send(c.reply(nil, ""))
}

func (s *server) settle(result error) error {
	settled := struct {
		Type    string `json:"type"`
		Aborted bool   `json:"aborted"`
		Error   string `json:"error,omitempty"`
	}{Type: "agent_settled", Aborted: errors.Is(result, context.Canceled)}
	if result != nil && !settled.Aborted {
		settled.Error = result.Error()
	}
	return s.send(settled)
}

func Run(ctx context.Context, session *coding.AgentSession, in io.Reader, out io.Writer) (err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	s := server{session: session, ctx: ctx, cancel: cancel, out: out}
	commands := make(chan commandRecord)
	go readCommands(ctx, bufio.NewReader(in), commands)
	defer func() {
		cancel(err)
		if s.done != nil {
			<-s.done
		}
		if r, ok := in.(io.Closer); ok && err != nil {
			r.Close()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case record, ok := <-commands:
			if !ok {
				return context.Cause(ctx)
			}
			if record.err != nil {
				return record.err
			}
			err = s.handle(record.command)
		case result := <-s.done:
			s.done = nil
			err = s.settle(result)
		}
		if err != nil {
			return err
		}
	}
}
