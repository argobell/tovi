package session

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/argobell/tovi/ai"
)

type headerJSON struct {
	Type string `json:"type"`
	Header
}

type entryJSON[T any] struct {
	Type      EntryType `json:"type"`
	ID        string    `json:"id"`
	ParentID  *string   `json:"parentId"`
	Timestamp time.Time `json:"timestamp"`
	Data      T         `json:",embed"`
}

func Open(path string) (*Session, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s := &Session{path: path, byID: make(map[string]int)}
	r := bufio.NewReader(f)
	for line := 1; ; line++ {
		data, readErr := r.ReadBytes('\n')
		if readErr != nil && readErr != io.EOF {
			return nil, readErr
		}
		if len(data) == 0 && line > 1 {
			break
		}
		if err := s.load(data, line == 1, readErr == io.EOF); err != nil {
			return nil, fmt.Errorf("%s: line %d: %w", path, line, err)
		}
		if s.tail != nil {
			break
		}
		s.size += int64(len(data))
		if readErr == io.EOF {
			s.needsNewline = true
			break
		}
	}
	return s, nil
}

func (s *Session) load(data jsontext.Value, first, last bool) error {
	if first {
		var h headerJSON
		if err := json.Unmarshal(data, &h); err != nil {
			return err
		}
		if h.Type != "session" || h.ID == "" || h.Timestamp.IsZero() {
			return errors.New("invalid session header")
		}
		if h.Version != version {
			return fmt.Errorf("unsupported session version %d", h.Version)
		}
		s.header = h.Header
		return nil
	}
	row := entryJSON[map[string]jsontext.Value]{ParentID: new(string)}
	if err := json.Unmarshal(data, &row); err != nil {
		if last && data.Kind() == '{' && errors.Is(err, io.ErrUnexpectedEOF) {
			s.tail = data
			return nil
		}
		return err
	}
	if row.ID == "" || row.Timestamp.IsZero() {
		return errors.New("invalid session entry")
	}
	if _, ok := s.byID[row.ID]; ok {
		return fmt.Errorf("duplicate entry %q", row.ID)
	}
	e := Entry{ID: row.ID, Timestamp: row.Timestamp}
	if row.ParentID != nil {
		e.ParentID = *row.ParentID
		if _, ok := s.byID[e.ParentID]; !ok {
			return fmt.Errorf("unknown parent %q", e.ParentID)
		}
	}
	switch row.Type {
	case Message:
		m, err := ai.DecodeMessage(row.Data["message"])
		if err != nil {
			return err
		}
		e.Data = MessageEntry{Message: m}
	default:
		return fmt.Errorf("unknown entry type %q", row.Type)
	}
	s.add(e)
	return nil
}

func (s *Session) discardTail() error {
	if s.tail == nil {
		return nil
	}
	f, err := os.OpenFile(s.path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	tail := make([]byte, len(s.tail)+1)
	n, err := f.ReadAt(tail, s.size)
	if err != nil && err != io.EOF {
		return err
	}
	if !bytes.Equal(tail[:n], s.tail) {
		return fmt.Errorf("session file changed: %s", s.path)
	}
	if err := f.Truncate(s.size); err != nil {
		return err
	}
	s.tail = nil
	return nil
}

func appendEntry[T EntryData](s *Session, data T) (string, error) {
	e := Entry{ID: s.nextID(), ParentID: s.leafID, Timestamp: time.Now().UTC(), Data: data}
	if s.path != "" {
		row := entryJSON[T]{Type: data.Type(), ID: e.ID, Timestamp: e.Timestamp, Data: data}
		if e.ParentID != "" {
			row.ParentID = &e.ParentID
		}
		line, err := json.Marshal(row)
		if err != nil {
			return "", err
		}
		if err := s.write(line); err != nil {
			return "", err
		}
	}
	s.add(e)
	return e.ID, nil
}

func (s *Session) write(data []byte) error {
	flags := os.O_WRONLY | os.O_APPEND
	creating := s.size == 0
	if creating {
		header, err := json.Marshal(headerJSON{"session", s.header})
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
			return err
		}
		data = append(append(header, '\n'), data...)
		flags |= os.O_CREATE | os.O_EXCL
	} else if s.needsNewline {
		data = append([]byte{'\n'}, data...)
	}
	if err := s.discardTail(); err != nil {
		return err
	}
	f, err := os.OpenFile(s.path, flags, 0600)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	n, err := f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		if creating {
			return errors.Join(err, os.Remove(s.path))
		}
		if n > 0 {
			s.tail = data[:n]
			return errors.Join(err, s.discardTail())
		}
		return err
	}
	s.size += int64(n)
	s.needsNewline = false
	return nil
}
