package session

import (
	"bufio"
	"cmp"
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

type entryJSON struct {
	Type      EntryType      `json:"type"`
	ID        string         `json:"id"`
	ParentID  *string        `json:"parentId"`
	Timestamp time.Time      `json:"timestamp"`
	Data      jsontext.Value `json:",embed"`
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
		data, err := r.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return nil, err
		}
		if len(data) == 0 && line > 1 {
			break
		}
		if err := s.load(data, line == 1); err != nil {
			return nil, fmt.Errorf("%s: line %d: %w", path, line, err)
		}
		if err == io.EOF {
			s.needsNewline = true
			break
		}
	}
	return s, nil
}

func (s *Session) load(data []byte, first bool) error {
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
	row := entryJSON{ParentID: new(string)}
	if err := json.Unmarshal(data, &row); err != nil {
		return err
	}
	if row.ID == "" || row.Timestamp.IsZero() {
		return errors.New("invalid session entry")
	}
	if _, ok := s.byID[row.ID]; ok {
		return fmt.Errorf("duplicate entry %q", row.ID)
	}
	payload, err := decodeEntryData(row.Type, row.Data)
	if err != nil {
		return err
	}
	e := Entry{ID: row.ID, Timestamp: row.Timestamp, Data: payload}
	if row.ParentID != nil {
		e.ParentID = *row.ParentID
		if e.ParentID == "" {
			return errors.New("missing parentId")
		}
		if _, ok := s.byID[e.ParentID]; !ok {
			return fmt.Errorf("unknown parent %q", e.ParentID)
		}
	}
	s.add(e)
	return nil
}

func decodeEntryData(kind EntryType, data jsontext.Value) (EntryData, error) {
	switch kind {
	case Message:
		var fields struct {
			Message jsontext.Value `json:"message"`
		}
		if err := json.Unmarshal(data, &fields); err != nil {
			return nil, err
		}
		m, err := ai.DecodeMessage(fields.Message)
		return MessageEntry{Message: m}, err
	default:
		return nil, fmt.Errorf("unknown entry type %q", kind)
	}
}

func (s *Session) write(e Entry) error {
	payload, err := json.Marshal(e.Data)
	if err != nil {
		return err
	}
	row := entryJSON{Type: e.Data.Type(), ID: e.ID, Timestamp: e.Timestamp, Data: payload}
	if e.ParentID != "" {
		row.ParentID = &e.ParentID
	}
	data, err := json.Marshal(row)
	if err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_APPEND
	if s.create {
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
	f, err := os.OpenFile(s.path, flags, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	if err := cmp.Or(err, f.Close()); err != nil {
		return err
	}
	s.create, s.needsNewline = false, false
	return nil
}
