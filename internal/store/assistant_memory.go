package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// AssistantMemory is one fact or preference the assistant keeps across chats for a
// user (Patch 5). The user sees, edits and deletes these in the assistant settings;
// the model only ever sees its own user's list.
type AssistantMemory struct {
	ID     int64  `json:"id"`
	Text   string `json:"text"`
	Source string `json:"source"` // user | assistant
	// Scope is MemoryGlobal (every chat) or MemoryStack (only chats about that
	// host+stack, Patch 7). HostID/Stack are empty for global memories.
	Scope   string    `json:"scope"`
	HostID  string    `json:"hostId,omitempty"`
	Stack   string    `json:"stack,omitempty"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// Memory scopes (assistant_memories.scope).
const (
	MemoryGlobal = "global"
	MemoryStack  = "stack"
)

// NormalizeMemoryScope folds anything unknown to global and clears the stack
// identity of a global memory, so stored rows always have one of two shapes.
func NormalizeMemoryScope(scope, hostID, stack string) (string, string, string) {
	if scope != MemoryStack || strings.TrimSpace(stack) == "" {
		return MemoryGlobal, "", ""
	}
	return MemoryStack, strings.TrimSpace(hostID), strings.TrimSpace(stack)
}

// MaxAssistantMemories per user: the whole list goes into every chat's context, so
// it stays small enough to read and to send.
const MaxAssistantMemories = 100

// Memory modes (assistant_memory_prefs.mode). The default, ask, means the assistant
// proposes a memory in the chat and the user confirms it with one click.
const (
	MemoryAsk  = "ask"
	MemoryAuto = "auto"
	MemoryOff  = "off"
)

// AssistantMemories lists a user's memories, oldest first (stable for the prompt).
func (s *Store) AssistantMemories(ctx context.Context, userID int64) ([]AssistantMemory, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, text, source, scope, host_id, stack, created, updated FROM assistant_memories WHERE user_id = ? ORDER BY scope, stack, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssistantMemory{}
	for rows.Next() {
		var m AssistantMemory
		var cr, up int64
		if err := rows.Scan(&m.ID, &m.Text, &m.Source, &m.Scope, &m.HostID, &m.Stack, &cr, &up); err != nil {
			return nil, err
		}
		m.Created, m.Updated = time.Unix(cr, 0), time.Unix(up, 0)
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddAssistantMemory stores one memory. An exact duplicate (case-insensitive) is
// returned as-is with created=false instead of a second row; past
// MaxAssistantMemories ok=false and nothing is stored.
func (s *Store) AddAssistantMemory(ctx context.Context, userID int64, text, source string) (AssistantMemory, bool, bool, error) {
	return s.AddAssistantMemoryScoped(ctx, userID, text, source, MemoryGlobal, "", "")
}

// AddAssistantMemoryScoped is AddAssistantMemory with a scope: a duplicate only
// counts within the same scope (the same fact may exist globally and per stack).
func (s *Store) AddAssistantMemoryScoped(ctx context.Context, userID int64, text, source, scope, hostID, stack string) (m AssistantMemory, created, ok bool, err error) {
	text = strings.TrimSpace(text)
	scope, hostID, stack = NormalizeMemoryScope(scope, hostID, stack)
	now := time.Now().Unix()
	var id int64
	var src string
	var cr, up int64
	err = s.db.QueryRowContext(ctx,
		`SELECT id, source, created, updated FROM assistant_memories
		 WHERE user_id = ? AND scope = ? AND host_id = ? AND stack = ? AND lower(text) = lower(?)`,
		userID, scope, hostID, stack, text).Scan(&id, &src, &cr, &up)
	switch {
	case err == nil:
		return AssistantMemory{ID: id, Text: text, Source: src, Scope: scope, HostID: hostID, Stack: stack, Created: time.Unix(cr, 0), Updated: time.Unix(up, 0)}, false, true, nil
	case !errors.Is(err, sql.ErrNoRows):
		return m, false, false, err
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM assistant_memories WHERE user_id = ?`, userID).Scan(&count); err != nil {
		return m, false, false, err
	}
	if count >= MaxAssistantMemories {
		return m, false, false, nil
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO assistant_memories (user_id, text, source, scope, host_id, stack, created, updated) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		userID, text, source, scope, hostID, stack, now, now)
	if err != nil {
		return m, false, false, err
	}
	id, _ = res.LastInsertId()
	return AssistantMemory{ID: id, Text: text, Source: source, Scope: scope, HostID: hostID, Stack: stack, Created: time.Unix(now, 0), Updated: time.Unix(now, 0)}, true, true, nil
}

// UpdateAssistantMemory rewrites one of the user's memories; another user's id (or a
// missing one) is ErrNotFound, so ids never leak across users.
func (s *Store) UpdateAssistantMemory(ctx context.Context, userID, id int64, text string) (AssistantMemory, error) {
	// keep the stored scope: read it back and write the same shape
	ms, err := s.AssistantMemories(ctx, userID)
	if err != nil {
		return AssistantMemory{}, err
	}
	for _, m := range ms {
		if m.ID == id {
			return s.UpdateAssistantMemoryScoped(ctx, userID, id, text, m.Scope, m.HostID, m.Stack)
		}
	}
	return AssistantMemory{}, ErrNotFound
}

// UpdateAssistantMemoryScoped rewrites text and scope of one of the user's memories.
func (s *Store) UpdateAssistantMemoryScoped(ctx context.Context, userID, id int64, text, scope, hostID, stack string) (AssistantMemory, error) {
	scope, hostID, stack = NormalizeMemoryScope(scope, hostID, stack)
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx,
		`UPDATE assistant_memories SET text = ?, source = 'user', scope = ?, host_id = ?, stack = ?, updated = ? WHERE user_id = ? AND id = ?`,
		strings.TrimSpace(text), scope, hostID, stack, now, userID, id)
	if err != nil {
		return AssistantMemory{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AssistantMemory{}, ErrNotFound
	}
	var m AssistantMemory
	var cr, up int64
	err = s.db.QueryRowContext(ctx,
		`SELECT id, text, source, scope, host_id, stack, created, updated FROM assistant_memories WHERE user_id = ? AND id = ?`,
		userID, id).Scan(&m.ID, &m.Text, &m.Source, &m.Scope, &m.HostID, &m.Stack, &cr, &up)
	m.Created, m.Updated = time.Unix(cr, 0), time.Unix(up, 0)
	return m, err
}

// DeleteAssistantMemory removes one of the user's memories (ErrNotFound when it
// isn't theirs).
func (s *Store) DeleteAssistantMemory(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM assistant_memories WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearAssistantMemories removes every memory of a user and says how many went.
func (s *Store) ClearAssistantMemories(ctx context.Context, userID int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM assistant_memories WHERE user_id = ?`, userID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// AssistantMemoryMode is the user's memory mode; ask until they change it.
func (s *Store) AssistantMemoryMode(ctx context.Context, userID int64) (string, error) {
	var mode string
	err := s.db.QueryRowContext(ctx, `SELECT mode FROM assistant_memory_prefs WHERE user_id = ?`, userID).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return MemoryAsk, nil
	}
	if err != nil {
		return "", err
	}
	switch mode {
	case MemoryAsk, MemoryAuto, MemoryOff:
		return mode, nil
	}
	return MemoryAsk, nil
}

// SetAssistantMemoryMode stores the user's memory mode (ask, auto or off).
func (s *Store) SetAssistantMemoryMode(ctx context.Context, userID int64, mode string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO assistant_memory_prefs (user_id, mode) VALUES (?, ?)
		 ON CONFLICT(user_id) DO UPDATE SET mode = excluded.mode`, userID, mode)
	return err
}
