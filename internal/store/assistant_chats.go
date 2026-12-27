package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Assistant chat history on the server (Patch 7): one row per conversation of a
// user, with the user/assistant text only. Attachments, thinking and tool
// results are never stored, so a reopened chat is the readable transcript and
// can continue from there. Another user's chat id is ErrNotFound everywhere.

type AssistantChat struct {
	ID           int64     `json:"id"`
	Title        string    `json:"title"`
	HostID       string    `json:"hostId,omitempty"`
	Stack        string    `json:"stack,omitempty"`
	MessageCount int       `json:"messageCount"`
	Created      time.Time `json:"created"`
	Updated      time.Time `json:"updated"`
}

type AssistantChatMessage struct {
	Role    string    `json:"role"` // user | assistant
	Text    string    `json:"text"`
	Created time.Time `json:"created"`
}

// Bounds: the chat UI stops at 40 user messages; history keeps the newest
// MaxAssistantChats conversations per user and prunes the rest on save.
const (
	MaxAssistantChats        = 100
	MaxAssistantChatMessages = 200
)

// ChatTitle is the first user message, one line, cut for the history list.
func ChatTitle(messages []AssistantChatMessage) string {
	for _, m := range messages {
		if m.Role != "user" {
			continue
		}
		title := strings.Join(strings.Fields(m.Text), " ")
		if r := []rune(title); len(r) > 80 {
			title = strings.TrimSpace(string(r[:80])) + "…"
		}
		return title
	}
	return ""
}

// AssistantChats lists a user's conversations, newest activity first.
func (s *Store) AssistantChats(ctx context.Context, userID int64) ([]AssistantChat, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT c.id, c.title, c.host_id, c.stack, c.created, c.updated,
		        (SELECT COUNT(*) FROM assistant_chat_messages m WHERE m.chat_id = c.id)
		 FROM assistant_chats c WHERE c.user_id = ? ORDER BY c.updated DESC, c.id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssistantChat{}
	for rows.Next() {
		var c AssistantChat
		var cr, up int64
		if err := rows.Scan(&c.ID, &c.Title, &c.HostID, &c.Stack, &cr, &up, &c.MessageCount); err != nil {
			return nil, err
		}
		c.Created, c.Updated = time.Unix(cr, 0), time.Unix(up, 0)
		out = append(out, c)
	}
	return out, rows.Err()
}

// AssistantChatWithMessages returns one of the user's chats and its transcript.
func (s *Store) AssistantChatWithMessages(ctx context.Context, userID, id int64) (AssistantChat, []AssistantChatMessage, error) {
	var c AssistantChat
	var cr, up int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id, title, host_id, stack, created, updated FROM assistant_chats WHERE user_id = ? AND id = ?`,
		userID, id).Scan(&c.ID, &c.Title, &c.HostID, &c.Stack, &cr, &up)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil, ErrNotFound
	}
	if err != nil {
		return c, nil, err
	}
	c.Created, c.Updated = time.Unix(cr, 0), time.Unix(up, 0)
	rows, err := s.db.QueryContext(ctx,
		`SELECT role, text, created FROM assistant_chat_messages WHERE chat_id = ? ORDER BY id`, id)
	if err != nil {
		return c, nil, err
	}
	defer rows.Close()
	msgs := []AssistantChatMessage{}
	for rows.Next() {
		var m AssistantChatMessage
		var at int64
		if err := rows.Scan(&m.Role, &m.Text, &at); err != nil {
			return c, nil, err
		}
		m.Created = time.Unix(at, 0)
		msgs = append(msgs, m)
	}
	c.MessageCount = len(msgs)
	return c, msgs, rows.Err()
}

// SaveAssistantChat stores a whole transcript: id 0 creates a chat (pruning the
// user's oldest past MaxAssistantChats), an existing id of the same user is
// replaced message by message in one transaction. Messages past the cap keep
// the newest ones, so a long chat never fails to save.
func (s *Store) SaveAssistantChat(ctx context.Context, userID, id int64, hostID, stack string, messages []AssistantChatMessage) (AssistantChat, error) {
	if len(messages) > MaxAssistantChatMessages {
		messages = messages[len(messages)-MaxAssistantChatMessages:]
	}
	now := time.Now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AssistantChat{}, err
	}
	defer tx.Rollback()
	title := ChatTitle(messages)
	if id == 0 {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO assistant_chats (user_id, title, host_id, stack, created, updated) VALUES (?, ?, ?, ?, ?, ?)`,
			userID, title, hostID, stack, now, now)
		if err != nil {
			return AssistantChat{}, err
		}
		id, _ = res.LastInsertId()
		// prune: keep the newest MaxAssistantChats of this user
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM assistant_chats WHERE user_id = ? AND id NOT IN
			 (SELECT id FROM assistant_chats WHERE user_id = ? ORDER BY updated DESC, id DESC LIMIT ?)`,
			userID, userID, MaxAssistantChats); err != nil {
			return AssistantChat{}, err
		}
	} else {
		res, err := tx.ExecContext(ctx,
			`UPDATE assistant_chats SET title = ?, host_id = ?, stack = ?, updated = ? WHERE user_id = ? AND id = ?`,
			title, hostID, stack, now, userID, id)
		if err != nil {
			return AssistantChat{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return AssistantChat{}, ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM assistant_chat_messages WHERE chat_id = ?`, id); err != nil {
			return AssistantChat{}, err
		}
	}
	for _, m := range messages {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO assistant_chat_messages (chat_id, role, text, created) VALUES (?, ?, ?, ?)`,
			id, m.Role, m.Text, now); err != nil {
			return AssistantChat{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return AssistantChat{}, err
	}
	c, _, err := s.AssistantChatWithMessages(ctx, userID, id)
	return c, err
}

// DeleteAssistantChat removes one of the user's chats (messages cascade).
func (s *Store) DeleteAssistantChat(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM assistant_chats WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearAssistantChats removes every chat of a user and says how many went.
func (s *Store) ClearAssistantChats(ctx context.Context, userID int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM assistant_chats WHERE user_id = ?`, userID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
