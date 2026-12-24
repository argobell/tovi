package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/argobell/tovi/ai"
)

const version = 1

type Header struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	CWD       string    `json:"cwd"`
}

type Entry struct {
	ID        string
	ParentID  string
	Timestamp time.Time
	Data      EntryData
}

type EntryData interface {
	entryData()
	Type() EntryType
}

type EntryType string

const Message EntryType = "message"

type MessageEntry struct {
	Message ai.Message `json:"message"`
}

func (MessageEntry) entryData()      {}
func (MessageEntry) Type() EntryType { return Message }

type Session struct {
	header       Header
	entries      []Entry
	byID         map[string]int
	leafID       string
	path         string
	create       bool
	needsNewline bool
}

func randomID(size int) string {
	b := make([]byte, size)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func New(cwd string) *Session {
	return &Session{
		header: Header{Version: version, ID: randomID(16), Timestamp: time.Now().UTC(), CWD: cwd},
		byID:   make(map[string]int),
	}
}

func Create(cwd, dir string) (*Session, error) {
	cwd, err := filepath.Abs(cwd)
	if err != nil {
		return nil, err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	s := New(cwd)
	s.path = filepath.Join(dir, s.header.ID+".jsonl")
	s.create = true
	return s, nil
}

func (s *Session) Header() Header   { return s.header }
func (s *Session) Entries() []Entry { return slices.Clone(s.entries) }
func (s *Session) LeafID() string   { return s.leafID }

func (s *Session) Branch(id string) error {
	if _, ok := s.byID[id]; id != "" && !ok {
		return fmt.Errorf("unknown entry %q", id)
	}
	s.leafID = id
	return nil
}

func (s *Session) add(e Entry) {
	s.byID[e.ID] = len(s.entries)
	s.entries = append(s.entries, e)
	s.leafID = e.ID
}

func (s *Session) nextID() string {
	for {
		id := randomID(4)
		if _, exists := s.byID[id]; !exists {
			return id
		}
	}
}

func (s *Session) AppendMessage(m ai.Message) (string, error) {
	if v := reflect.ValueOf(m); m == nil || v.Kind() == reflect.Pointer && v.IsNil() {
		return "", errors.New("missing message")
	}
	var reason ai.StopReason
	switch reply := m.(type) {
	case ai.AssistantMessage:
		reason = reply.StopReason
	case *ai.AssistantMessage:
		reason = reply.StopReason
	}
	if reason == ai.StopPending {
		return "", errors.New("cannot append a pending assistant message")
	}
	e := Entry{ID: s.nextID(), ParentID: s.leafID, Timestamp: time.Now().UTC(), Data: MessageEntry{Message: m}}
	if s.path != "" {
		if err := s.write(e); err != nil {
			return "", err
		}
	}
	s.add(e)
	return e.ID, nil
}

func (s *Session) Messages() []ai.Message {
	var messages []ai.Message
	for id := s.leafID; id != ""; {
		e := s.entries[s.byID[id]]
		if data, ok := e.Data.(MessageEntry); ok {
			messages = append(messages, data.Message)
		}
		id = e.ParentID
	}
	slices.Reverse(messages)
	return messages
}
