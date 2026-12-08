package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// PushState is what a push check remembers between pings. The token lives only here, never
// in Check, so listings and exports of checks can't leak it.
type PushState struct {
	Token   string
	Last    time.Time // newest heartbeat (up or down); zero while waiting for the first
	Started time.Time // newest /start call
	Body    string    // tail of the newest POST body
}

// NewPushToken returns a fresh secret for a push URL.
func NewPushToken() string {
	b := make([]byte, 24)
	rand.Read(b) //nolint:errcheck // never fails
	return "push_" + hex.EncodeToString(b)
}

func fromMillis(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// PushState returns the push data of a check.
func (s *Store) PushState(ctx context.Context, id int64) (PushState, error) {
	var p PushState
	var last, started int64
	err := s.db.QueryRowContext(ctx, `SELECT push_token, push_last, push_started, push_body FROM checks WHERE id = ?`, id).
		Scan(&p.Token, &last, &started, &p.Body)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	p.Last, p.Started = fromMillis(last), fromMillis(started)
	return p, err
}

// CheckByPushToken finds the push check of a URL.
func (s *Store) CheckByPushToken(ctx context.Context, token string) (Check, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM checks WHERE push_token = ? AND push_token != '' AND kind = 'push'`, token).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Check{}, ErrNotFound
	}
	if err != nil {
		return Check{}, err
	}
	return s.CheckByID(ctx, id)
}

// SetPushBeat records a heartbeat; it ends a started run.
func (s *Store) SetPushBeat(ctx context.Context, id int64, at time.Time, body string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE checks SET push_last = ?, push_started = 0, push_body = ? WHERE id = ?`, at.UnixMilli(), body, id)
	return err
}

// SetPushStart records that a run started.
func (s *Store) SetPushStart(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE checks SET push_started = ? WHERE id = ?`, at.UnixMilli(), id)
	return err
}

// SetPushToken replaces the secret; the old URL stops working at once.
func (s *Store) SetPushToken(ctx context.Context, id int64, token string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE checks SET push_token = ? WHERE id = ? AND kind = 'push'`, token, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// syncPush gives a saved push check its token and forgets heartbeats of a disabled one, so
// re-enabling waits for a first ping again.
func syncPush(ctx context.Context, tx *sql.Tx, c Check) error {
	if c.Kind != "push" {
		_, err := tx.ExecContext(ctx, `UPDATE checks SET push_token = '', push_last = 0, push_started = 0, push_body = '' WHERE id = ?`, c.ID)
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE checks SET push_token = ? WHERE id = ? AND push_token = ''`, NewPushToken(), c.ID); err != nil {
		return err
	}
	if !c.Enabled {
		_, err := tx.ExecContext(ctx, `UPDATE checks SET push_last = 0, push_started = 0 WHERE id = ?`, c.ID)
		return err
	}
	return nil
}

// ExpiryWarned is the expiry milestone a check already announced.
func (s *Store) ExpiryWarned(ctx context.Context, id int64) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT expiry_warned FROM checks WHERE id = ?`, id).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetExpiryWarned remembers an announced milestone.
func (s *Store) SetExpiryWarned(ctx context.Context, id int64, v string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE checks SET expiry_warned = ? WHERE id = ?`, v, id)
	return err
}
