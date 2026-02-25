package session

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
	_ "modernc.org/sqlite"
)

const (
	driverName = "sqlite"
)

// Session represents one chat session.
type Session struct {
	ID        string            `json:"id"`
	Model     string            `json:"model"`
	Summary   string            `json:"summary"`
	Accum     Usage             `json:"accum_usage"`
	Usages    []TurnUsage       `json:"usages"`
	Messages  []*schema.Message `json:"messages"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// Usage tracks token usage counters.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	ModelCalls       int `json:"model_calls"`
}

// TurnUsage is one-turn token usage snapshot.
type TurnUsage struct {
	TurnIndex               int       `json:"turn_index"`
	TurnPromptTokens        int       `json:"turn_prompt_tokens"`
	TurnCompletionTokens    int       `json:"turn_completion_tokens"`
	TurnTotalTokens         int       `json:"turn_total_tokens"`
	TurnModelCalls          int       `json:"turn_model_calls"`
	SessionPromptTokens     int       `json:"session_prompt_tokens"`
	SessionCompletionTokens int       `json:"session_completion_tokens"`
	SessionTotalTokens      int       `json:"session_total_tokens"`
	SessionModelCalls       int       `json:"session_model_calls"`
	CreatedAt               time.Time `json:"created_at"`
}

func (u Usage) IsZero() bool {
	return u.PromptTokens == 0 &&
		u.CompletionTokens == 0 &&
		u.TotalTokens == 0 &&
		u.ModelCalls == 0
}

func (u Usage) Add(delta Usage) Usage {
	u.PromptTokens += delta.PromptTokens
	u.CompletionTokens += delta.CompletionTokens
	u.TotalTokens += delta.TotalTokens
	u.ModelCalls += delta.ModelCalls
	return u
}

// Meta is a lightweight session list item.
type Meta struct {
	ID        string    `json:"id"`
	Model     string    `json:"model"`
	Summary   string    `json:"summary"`
	Accum     Usage     `json:"accum_usage"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Store is a SQLite-backed session store.
type Store struct {
	db *sql.DB
}

// NewStore creates a SQLite-backed session store.
func NewStore(dbPath string) (*Store, error) {
	path := strings.TrimSpace(dbPath)
	if path == "" {
		path = "data/gogent.db"
	}
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
	}

	db, err := sql.Open(driverName, path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	if err := initSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Close closes database handle.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Create creates a session.
func (s *Store) Create(defaultModel string) (*Session, error) {
	now := time.Now().UTC()
	createdAt := formatTS(now)
	for i := 0; i < 8; i++ {
		id := newSessionID()
		_, err := s.db.Exec(`
INSERT INTO sessions (
  id, model, summary,
  accum_prompt_tokens, accum_completion_tokens, accum_total_tokens, accum_model_calls,
  created_at, updated_at
		) VALUES (?, ?, '', 0, 0, 0, 0, ?, ?)`,
			id, strings.TrimSpace(defaultModel), createdAt, createdAt,
		)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "constraint failed") {
				continue
			}
			return nil, err
		}
		ss, ok := s.Get(id)
		if ok {
			return ss, nil
		}
		break
	}
	return nil, fmt.Errorf("create session failed")
}

// Exists checks if session exists.
func (s *Store) Exists(id string) bool {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM sessions WHERE id = ? LIMIT 1`, strings.TrimSpace(id)).Scan(&one)
	return err == nil
}

// Get returns a cloned session.
func (s *Store) Get(id string) (*Session, bool) {
	var (
		ss           Session
		createdAtRaw string
		updatedAtRaw string
	)

	row := s.db.QueryRow(`
SELECT
  id, model, summary,
  accum_prompt_tokens, accum_completion_tokens, accum_total_tokens, accum_model_calls,
  created_at, updated_at
FROM sessions
WHERE id = ?`, strings.TrimSpace(id))
	if err := row.Scan(
		&ss.ID,
		&ss.Model,
		&ss.Summary,
		&ss.Accum.PromptTokens,
		&ss.Accum.CompletionTokens,
		&ss.Accum.TotalTokens,
		&ss.Accum.ModelCalls,
		&createdAtRaw,
		&updatedAtRaw,
	); err != nil {
		return nil, false
	}
	ss.CreatedAt = parseTS(createdAtRaw)
	ss.UpdatedAt = parseTS(updatedAtRaw)

	rows, err := s.db.Query(`
SELECT message_json
FROM session_messages
WHERE session_id = ?
ORDER BY seq ASC`, ss.ID)
	if err != nil {
		return nil, false
	}
	defer rows.Close()

	ss.Messages = make([]*schema.Message, 0, 32)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, false
		}
		msg := &schema.Message{}
		if err := json.Unmarshal([]byte(raw), msg); err != nil {
			continue
		}
		ss.Messages = append(ss.Messages, msg)
	}

	usageRows, err := s.db.Query(`
SELECT
  turn_index,
  turn_prompt_tokens, turn_completion_tokens, turn_total_tokens, turn_model_calls,
  session_prompt_tokens, session_completion_tokens, session_total_tokens, session_model_calls,
  created_at
FROM session_usages
WHERE session_id = ?
ORDER BY turn_index ASC`, ss.ID)
	if err != nil {
		return nil, false
	}
	defer usageRows.Close()

	ss.Usages = make([]TurnUsage, 0, 32)
	for usageRows.Next() {
		var (
			item         TurnUsage
			createdAtRaw string
		)
		if err := usageRows.Scan(
			&item.TurnIndex,
			&item.TurnPromptTokens,
			&item.TurnCompletionTokens,
			&item.TurnTotalTokens,
			&item.TurnModelCalls,
			&item.SessionPromptTokens,
			&item.SessionCompletionTokens,
			&item.SessionTotalTokens,
			&item.SessionModelCalls,
			&createdAtRaw,
		); err != nil {
			return nil, false
		}
		item.CreatedAt = parseTS(createdAtRaw)
		ss.Usages = append(ss.Usages, item)
	}

	return cloneSession(&ss), true
}

// List returns all session metas.
func (s *Store) List() []Meta {
	rows, err := s.db.Query(`
SELECT
  id, model, summary,
  accum_prompt_tokens, accum_completion_tokens, accum_total_tokens, accum_model_calls,
  created_at, updated_at
FROM sessions`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	items := make([]Meta, 0, 64)
	for rows.Next() {
		var (
			it           Meta
			createdAtRaw string
			updatedAtRaw string
		)
		if err := rows.Scan(
			&it.ID,
			&it.Model,
			&it.Summary,
			&it.Accum.PromptTokens,
			&it.Accum.CompletionTokens,
			&it.Accum.TotalTokens,
			&it.Accum.ModelCalls,
			&createdAtRaw,
			&updatedAtRaw,
		); err != nil {
			continue
		}
		it.CreatedAt = parseTS(createdAtRaw)
		it.UpdatedAt = parseTS(updatedAtRaw)
		items = append(items, it)
	}
	return items
}

// Delete deletes a session.
func (s *Store) Delete(id string) bool {
	res, err := s.db.Exec(`DELETE FROM sessions WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return false
	}
	n, err := res.RowsAffected()
	return err == nil && n > 0
}

// SetModel updates session model.
func (s *Store) SetModel(id, model string) bool {
	res, err := s.db.Exec(
		`UPDATE sessions SET model = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(model),
		formatTS(time.Now().UTC()),
		strings.TrimSpace(id),
	)
	if err != nil {
		return false
	}
	n, err := res.RowsAffected()
	return err == nil && n > 0
}

// AppendMessages appends messages to session.
func (s *Store) AppendMessages(id string, msgs ...*schema.Message) bool {
	if len(msgs) == 0 {
		return true
	}

	tx, err := s.db.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()

	var baseSeq int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(seq), 0) FROM session_messages WHERE session_id = ?`,
		strings.TrimSpace(id),
	).Scan(&baseSeq); err != nil {
		return false
	}

	inserted := 0
	for _, m := range msgs {
		if m == nil {
			continue
		}
		payload, err := json.Marshal(m)
		if err != nil {
			continue
		}
		baseSeq++
		if _, err := tx.Exec(
			`INSERT INTO session_messages (session_id, seq, message_json, created_at) VALUES (?, ?, ?, ?)`,
			strings.TrimSpace(id),
			baseSeq,
			string(payload),
			formatTS(time.Now().UTC()),
		); err != nil {
			return false
		}
		inserted++
	}

	if inserted > 0 {
		res, err := tx.Exec(`UPDATE sessions SET updated_at = ? WHERE id = ?`, formatTS(time.Now().UTC()), strings.TrimSpace(id))
		if err != nil {
			return false
		}
		affected, err := res.RowsAffected()
		if err != nil || affected == 0 {
			return false
		}
	}

	return tx.Commit() == nil
}

// AddUsage increments session cumulative usage and returns updated totals.
func (s *Store) AddUsage(id string, delta Usage) (Usage, bool) {
	sessionID := strings.TrimSpace(id)
	if delta.IsZero() {
		u, ok := s.getUsage(sessionID)
		return u, ok
	}

	res, err := s.db.Exec(`
UPDATE sessions
SET
  accum_prompt_tokens = accum_prompt_tokens + ?,
  accum_completion_tokens = accum_completion_tokens + ?,
  accum_total_tokens = accum_total_tokens + ?,
  accum_model_calls = accum_model_calls + ?,
  updated_at = ?
WHERE id = ?`,
		delta.PromptTokens,
		delta.CompletionTokens,
		delta.TotalTokens,
		delta.ModelCalls,
		formatTS(time.Now().UTC()),
		sessionID,
	)
	if err != nil {
		return Usage{}, false
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return Usage{}, false
	}
	return s.getUsage(sessionID)
}

// RecordTurnUsage persists one turn's usage and updates cumulative session totals atomically.
func (s *Store) RecordTurnUsage(id string, turn Usage) (TurnUsage, bool) {
	sessionID := strings.TrimSpace(id)
	if sessionID == "" {
		return TurnUsage{}, false
	}

	tx, err := s.db.Begin()
	if err != nil {
		return TurnUsage{}, false
	}
	defer tx.Rollback()

	var current Usage
	if err := tx.QueryRow(`
SELECT
  accum_prompt_tokens, accum_completion_tokens, accum_total_tokens, accum_model_calls
FROM sessions
WHERE id = ?`, sessionID).Scan(
		&current.PromptTokens,
		&current.CompletionTokens,
		&current.TotalTokens,
		&current.ModelCalls,
	); err != nil {
		return TurnUsage{}, false
	}

	updated := current.Add(turn)
	now := formatTS(time.Now().UTC())
	res, err := tx.Exec(`
UPDATE sessions
SET
  accum_prompt_tokens = ?,
  accum_completion_tokens = ?,
  accum_total_tokens = ?,
  accum_model_calls = ?,
  updated_at = ?
WHERE id = ?`,
		updated.PromptTokens,
		updated.CompletionTokens,
		updated.TotalTokens,
		updated.ModelCalls,
		now,
		sessionID,
	)
	if err != nil {
		return TurnUsage{}, false
	}
	affected, err := res.RowsAffected()
	if err != nil || affected == 0 {
		return TurnUsage{}, false
	}

	var turnIndex int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(turn_index), 0) + 1 FROM session_usages WHERE session_id = ?`,
		sessionID,
	).Scan(&turnIndex); err != nil {
		return TurnUsage{}, false
	}

	snapshot := TurnUsage{
		TurnIndex:               turnIndex,
		TurnPromptTokens:        turn.PromptTokens,
		TurnCompletionTokens:    turn.CompletionTokens,
		TurnTotalTokens:         turn.TotalTokens,
		TurnModelCalls:          turn.ModelCalls,
		SessionPromptTokens:     updated.PromptTokens,
		SessionCompletionTokens: updated.CompletionTokens,
		SessionTotalTokens:      updated.TotalTokens,
		SessionModelCalls:       updated.ModelCalls,
		CreatedAt:               parseTS(now),
	}

	if _, err := tx.Exec(`
INSERT INTO session_usages (
  session_id, turn_index,
  turn_prompt_tokens, turn_completion_tokens, turn_total_tokens, turn_model_calls,
  session_prompt_tokens, session_completion_tokens, session_total_tokens, session_model_calls,
  created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sessionID,
		snapshot.TurnIndex,
		snapshot.TurnPromptTokens,
		snapshot.TurnCompletionTokens,
		snapshot.TurnTotalTokens,
		snapshot.TurnModelCalls,
		snapshot.SessionPromptTokens,
		snapshot.SessionCompletionTokens,
		snapshot.SessionTotalTokens,
		snapshot.SessionModelCalls,
		now,
	); err != nil {
		return TurnUsage{}, false
	}

	if err := tx.Commit(); err != nil {
		return TurnUsage{}, false
	}
	return snapshot, true
}

// SetSummaryAndTrim sets summary and keeps only the latest N messages.
func (s *Store) SetSummaryAndTrim(id, summary string, keepRecent int) bool {
	sessionID := strings.TrimSpace(id)
	tx, err := s.db.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()

	res, err := tx.Exec(
		`UPDATE sessions SET summary = ?, updated_at = ? WHERE id = ?`,
		summary,
		formatTS(time.Now().UTC()),
		sessionID,
	)
	if err != nil {
		return false
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false
	}

	if keepRecent > 0 {
		if _, err := tx.Exec(`
DELETE FROM session_messages
WHERE session_id = ?
  AND seq NOT IN (
    SELECT seq FROM session_messages
    WHERE session_id = ?
    ORDER BY seq DESC
    LIMIT ?
  )`,
			sessionID, sessionID, keepRecent,
		); err != nil {
			return false
		}
	}

	return tx.Commit() == nil
}

func (s *Store) getUsage(sessionID string) (Usage, bool) {
	var u Usage
	err := s.db.QueryRow(`
SELECT
  accum_prompt_tokens, accum_completion_tokens, accum_total_tokens, accum_model_calls
FROM sessions
WHERE id = ?`, sessionID).Scan(
		&u.PromptTokens,
		&u.CompletionTokens,
		&u.TotalTokens,
		&u.ModelCalls,
	)
	if err != nil {
		return Usage{}, false
	}
	return u, true
}

func initSchema(db *sql.DB) error {
	stmts := []string{
		`PRAGMA foreign_keys = ON`,
		`CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY,
  model TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  accum_prompt_tokens INTEGER NOT NULL DEFAULT 0,
  accum_completion_tokens INTEGER NOT NULL DEFAULT 0,
  accum_total_tokens INTEGER NOT NULL DEFAULT 0,
  accum_model_calls INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
)`,
		`CREATE TABLE IF NOT EXISTS session_messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  message_json TEXT NOT NULL,
  created_at TEXT NOT NULL,
  FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE,
  UNIQUE(session_id, seq)
)`,
		`CREATE TABLE IF NOT EXISTS session_usages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id TEXT NOT NULL,
  turn_index INTEGER NOT NULL,
  turn_prompt_tokens INTEGER NOT NULL DEFAULT 0,
  turn_completion_tokens INTEGER NOT NULL DEFAULT 0,
  turn_total_tokens INTEGER NOT NULL DEFAULT 0,
  turn_model_calls INTEGER NOT NULL DEFAULT 0,
  session_prompt_tokens INTEGER NOT NULL DEFAULT 0,
  session_completion_tokens INTEGER NOT NULL DEFAULT 0,
  session_total_tokens INTEGER NOT NULL DEFAULT 0,
  session_model_calls INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE,
  UNIQUE(session_id, turn_index)
)`,
		`CREATE INDEX IF NOT EXISTS idx_session_messages_session_seq ON session_messages(session_id, seq)`,
		`CREATE INDEX IF NOT EXISTS idx_session_usages_session_turn ON session_usages(session_id, turn_index)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_updated_at ON sessions(updated_at DESC)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func cloneSession(src *Session) *Session {
	out := &Session{
		ID:        src.ID,
		Model:     src.Model,
		Summary:   src.Summary,
		Accum:     src.Accum,
		CreatedAt: src.CreatedAt,
		UpdatedAt: src.UpdatedAt,
		Usages:    make([]TurnUsage, 0, len(src.Usages)),
		Messages:  make([]*schema.Message, 0, len(src.Messages)),
	}
	out.Usages = append(out.Usages, src.Usages...)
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

func formatTS(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTS(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	return time.Time{}
}
