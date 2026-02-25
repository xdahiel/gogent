package session

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/cloudwego/eino/schema"
)

// Session represents one chat session.
type Session struct {
	ID        string            `json:"id"`
	Model     string            `json:"model"`
	Summary   string            `json:"summary"`
	Messages  []*schema.Message `json:"messages"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// Meta is a lightweight session list item.
type Meta struct {
	ID        string    `json:"id"`
	Model     string    `json:"model"`
	Summary   string    `json:"summary"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Store is an in-memory session store.
type Store struct {
	mu       sync.RWMutex
	sessions map[string]*Session
}

// NewStore creates a session store.
func NewStore() *Store {
	return &Store{sessions: make(map[string]*Session)}
}

// Create creates a session.
func (s *Store) Create(defaultModel string) *Session {
	now := time.Now().UTC()
	ss := &Session{
		ID:        newSessionID(),
		Model:     defaultModel,
		Messages:  make([]*schema.Message, 0, 32),
		CreatedAt: now,
		UpdatedAt: now,
	}

	s.mu.Lock()
	s.sessions[ss.ID] = ss
	s.mu.Unlock()

	return cloneSession(ss)
}

// Exists checks if session exists.
func (s *Store) Exists(id string) bool {
	s.mu.RLock()
	_, ok := s.sessions[id]
	s.mu.RUnlock()
	return ok
}

// Get returns a cloned session.
func (s *Store) Get(id string) (*Session, bool) {
	s.mu.RLock()
	ss, ok := s.sessions[id]
	s.mu.RUnlock()
	if !ok {
		return nil, false
	}
	return cloneSession(ss), true
}

// List returns all session metas.
func (s *Store) List() []Meta {
	s.mu.RLock()
	items := make([]Meta, 0, len(s.sessions))
	for _, ss := range s.sessions {
		items = append(items, Meta{
			ID:        ss.ID,
			Model:     ss.Model,
			Summary:   ss.Summary,
			CreatedAt: ss.CreatedAt,
			UpdatedAt: ss.UpdatedAt,
		})
	}
	s.mu.RUnlock()

	return items
}

// Delete deletes a session.
func (s *Store) Delete(id string) bool {
	s.mu.Lock()
	_, ok := s.sessions[id]
	if ok {
		delete(s.sessions, id)
	}
	s.mu.Unlock()
	return ok
}

// SetModel updates session model.
func (s *Store) SetModel(id, model string) bool {
	s.mu.Lock()
	ss, ok := s.sessions[id]
	if ok {
		ss.Model = model
		ss.UpdatedAt = time.Now().UTC()
	}
	s.mu.Unlock()
	return ok
}

// AppendMessages appends messages to session.
func (s *Store) AppendMessages(id string, msgs ...*schema.Message) bool {
	if len(msgs) == 0 {
		return true
	}
	s.mu.Lock()
	ss, ok := s.sessions[id]
	if ok {
		for _, m := range msgs {
			if m == nil {
				continue
			}
			clone := *m
			ss.Messages = append(ss.Messages, &clone)
		}
		ss.UpdatedAt = time.Now().UTC()
	}
	s.mu.Unlock()
	return ok
}

// SetSummaryAndTrim sets summary and keeps only the latest N messages.
func (s *Store) SetSummaryAndTrim(id, summary string, keepRecent int) bool {
	s.mu.Lock()
	ss, ok := s.sessions[id]
	if ok {
		ss.Summary = summary
		if keepRecent > 0 && len(ss.Messages) > keepRecent {
			ss.Messages = append([]*schema.Message(nil), ss.Messages[len(ss.Messages)-keepRecent:]...)
		}
		ss.UpdatedAt = time.Now().UTC()
	}
	s.mu.Unlock()
	return ok
}

func cloneSession(src *Session) *Session {
	out := &Session{
		ID:        src.ID,
		Model:     src.Model,
		Summary:   src.Summary,
		CreatedAt: src.CreatedAt,
		UpdatedAt: src.UpdatedAt,
		Messages:  make([]*schema.Message, 0, len(src.Messages)),
	}
	for _, m := range src.Messages {
		if m == nil {
			continue
		}
		clone := *m
		out.Messages = append(out.Messages, &clone)
	}
	return out
}

func newSessionID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("sess_%d", time.Now().UnixNano())
	}
	return "sess_" + hex.EncodeToString(buf)
}
