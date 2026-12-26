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
	"sync/atomic"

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

type run struct {
	ctx, ready context.Context
	cancel     context.CancelFunc
	done       chan error
	started    chan struct{}
	written    chan struct{}
	writeErr   chan error
}

type server struct {
	session *coding.AgentSession
	ctx     context.Context
	out     io.Writer
	outMu   sync.Mutex
	run     atomic.Pointer[run]
}

func (s *server) write(data []byte, err error) error {
	if err != nil {
		return err
	}
	s.outMu.Lock()
	defer s.outMu.Unlock()
	_, err = s.out.Write(append(data, '\n'))
	return err
}

func (s *server) send(value any) error { return s.write(json.Marshal(value)) }

func (s *server) event(event coding.Event) {
	r := s.run.Load()
	if r == nil || s.ctx.Err() != nil {
		return
	}
	if event.Type() == agent.AgentStart {
		close(r.started)
		select {
		case <-r.ready.Done():
		case <-r.ctx.Done():
			return
		}
		defer close(r.written)
	}
	if err := s.write(coding.MarshalEvent(event)); err != nil {
		select {
		case r.writeErr <- err:
		default:
		}
		r.cancel()
	}
}

func (s *server) handle(ctx context.Context, c command) error {
	if c.parseErr != nil {
		if c.Type == "" {
			c.Type = "parse"
		}
		return s.send(c.reply(nil, c.parseErr.Error()))
	}
	switch c.Type {
	case "prompt":
		if c.Images != nil && string(c.Images) != "null" {
			return s.send(c.reply(nil, "image input is not supported"))
		}
		if strings.TrimSpace(c.Message) == "" {
			return s.send(c.reply(nil, "missing message"))
		}
		if s.run.Load() != nil {
			return s.send(c.reply(nil, agent.ErrBusy.Error()))
		}
		runCtx, cancel := context.WithCancel(ctx)
		readyCtx, allow := context.WithCancel(context.Background())
		defer allow()
		r := &run{
			ctx: runCtx, ready: readyCtx, cancel: cancel,
			done: make(chan error, 1), started: make(chan struct{}),
			written: make(chan struct{}), writeErr: make(chan error, 1),
		}
		s.run.Store(r)
		go func() {
			_, err := s.session.Prompt(runCtx, ai.Text(c.Message))
			r.done <- err
		}()
		select {
		case <-r.started:
			if err := s.send(c.reply(nil, "")); err != nil {
				cancel()
				return err
			}
			allow()
			select {
			case <-r.written:
			case <-ctx.Done():
				return context.Cause(ctx)
			}
			return nil
		case err := <-r.done:
			s.run.Store(nil)
			if writeErr := take(r.writeErr); writeErr != nil {
				return writeErr
			}
			message := ""
			if err != nil {
				message = err.Error()
			}
			return s.send(c.reply(nil, message))
		case <-ctx.Done():
			allow()
			return context.Cause(ctx)
		}
	case "abort":
		if r := s.run.Load(); r != nil {
			r.cancel()
		}
		return s.send(c.reply(nil, ""))
	case "get_state":
		state := s.session.State()
		data := struct {
			SessionID       string `json:"sessionId"`
			IsRunning       bool   `json:"isRunning"`
			MessageCount    int    `json:"messageCount"`
			PendingSteering int    `json:"pendingSteering"`
			PendingFollowUp int    `json:"pendingFollowUp"`
			ErrorMessage    string `json:"errorMessage,omitempty"`
		}{s.session.Header().ID, s.run.Load() != nil, len(state.Messages), state.PendingSteering, state.PendingFollowUp, state.ErrorMessage}
		return s.send(c.reply(data, ""))
	case "get_messages":
		return s.send(c.reply(struct {
			Messages []ai.Message `json:"messages"`
		}{s.session.State().Messages}, ""))
	default:
		return s.send(c.reply(nil, "unknown command"))
	}
}

func take(errors chan error) error {
	select {
	case err := <-errors:
		return err
	default:
		return nil
	}
}

func Run(ctx context.Context, session *coding.AgentSession, in io.Reader, out io.Writer) (err error) {
	ctx, cancel := context.WithCancel(ctx)
	s := server{session: session, ctx: ctx, out: out}
	reader := bufio.NewReader(in)
	commands := make(chan commandRecord)
	go readCommands(ctx, reader, commands)
	unsubscribe := session.Subscribe(s.event)
	defer func() {
		cancel()
		if r := s.run.Load(); r != nil {
			r.cancel()
			<-r.done
		}
		unsubscribe()
		if r, ok := in.(io.Closer); ok && err != nil {
			r.Close()
		}
	}()
	for {
		var done <-chan error
		if r := s.run.Load(); r != nil {
			done = r.done
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case record, ok := <-commands:
			if !ok {
				return nil
			}
			if record.err != nil {
				return record.err
			}
			err = s.handle(ctx, record.command)
		case result := <-done:
			r := s.run.Load()
			s.run.Store(nil)
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			if r == nil {
				continue
			}
			if writeErr := take(r.writeErr); writeErr != nil {
				return writeErr
			}
			settled := struct {
				Type    string `json:"type"`
				Aborted bool   `json:"aborted"`
				Error   string `json:"error,omitempty"`
			}{Type: "agent_settled", Aborted: errors.Is(result, context.Canceled)}
			if result != nil && !settled.Aborted {
				settled.Error = result.Error()
			}
			err = s.send(settled)
		}
		if err != nil {
			return err
		}
	}
}
