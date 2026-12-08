package store

import (
	"context"
	"database/sql"
	"time"
)

// Delivery is one alert on its way to one channel.
type Delivery struct {
	ID        int64
	ChannelID int64
	Created   time.Time
	Updated   time.Time
	Next      time.Time // when to try again ("retry")
	Status    string    // sent | retry | failed | held | summarized
	Attempts  int
	Critical  bool
	Key       string // reminders: which outage
	Title     string
	Error     string
	Payload   string // the message as JSON, needed until it is sent
}

const deliveryCols = `id, channel_id, created_at, updated_at, next_at, status, attempts, critical, key, title, error, payload`

func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func fromUnix(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(v, 0)
}

// AddDelivery records a new delivery.
func (s *Store) AddDelivery(ctx context.Context, d Delivery) error {
	return insertDelivery(ctx, s.db, d)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func insertDelivery(ctx context.Context, db execer, d Delivery) error {
	_, err := db.ExecContext(ctx, `INSERT INTO deliveries (channel_id, created_at, updated_at, next_at, status, attempts, critical, key, title, error, payload)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		d.ChannelID, unix(d.Created), unix(d.Updated), unix(d.Next), d.Status, d.Attempts, d.Critical, d.Key, d.Title, d.Error, d.Payload)
	return err
}

// UpdateDelivery stores the outcome of an attempt.
func (s *Store) UpdateDelivery(ctx context.Context, d Delivery) error {
	_, err := s.db.ExecContext(ctx, `UPDATE deliveries SET updated_at=?, next_at=?, status=?, attempts=?, error=?, payload=? WHERE id=?`,
		unix(d.Updated), unix(d.Next), d.Status, d.Attempts, d.Error, d.Payload, d.ID)
	return err
}

func (s *Store) deliveries(ctx context.Context, where string, args ...any) ([]Delivery, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+deliveryCols+` FROM deliveries WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Delivery
	for rows.Next() {
		var d Delivery
		var created, updated, next int64
		if err := rows.Scan(&d.ID, &d.ChannelID, &created, &updated, &next, &d.Status, &d.Attempts, &d.Critical, &d.Key, &d.Title, &d.Error, &d.Payload); err != nil {
			return nil, err
		}
		d.Created, d.Updated, d.Next = fromUnix(created), fromUnix(updated), fromUnix(next)
		out = append(out, d)
	}
	return out, rows.Err()
}

// DueDeliveries returns failed deliveries that may be tried again.
func (s *Store) DueDeliveries(ctx context.Context, now time.Time) ([]Delivery, error) {
	return s.deliveries(ctx, `status='retry' AND next_at <= ? ORDER BY id LIMIT 200`, now.Unix())
}

// HeldDeliveries returns what quiet hours are holding back.
func (s *Store) HeldDeliveries(ctx context.Context) ([]Delivery, error) {
	return s.deliveries(ctx, `status='held' ORDER BY channel_id, id`)
}

// Undelivered returns alerts that have not got through, newest first.
func (s *Store) Undelivered(ctx context.Context, limit int) ([]Delivery, error) {
	return s.deliveries(ctx, `status IN ('retry','failed') ORDER BY id DESC LIMIT ?`, limit)
}

// SummarizeHeld replaces held alerts by their summary in one step, so a restart can
// neither lose nor repeat it.
func (s *Store) SummarizeHeld(ctx context.Context, ids []int64, summary Delivery) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE deliveries SET status='summarized', payload='', updated_at=? WHERE id=?`, unix(summary.Created), id); err != nil {
			return err
		}
	}
	if err := insertDelivery(ctx, tx, summary); err != nil {
		return err
	}
	return tx.Commit()
}

// LastDelivered returns when each channel last got an alert through.
func (s *Store) LastDelivered(ctx context.Context) (map[int64]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT channel_id, MAX(updated_at) FROM deliveries WHERE status='sent' GROUP BY channel_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var id, at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = fromUnix(at)
	}
	return out, rows.Err()
}

// LastKeyed returns when a delivery with this key was last created for a channel.
func (s *Store) LastKeyed(ctx context.Context, channelID int64, key string) (time.Time, error) {
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(created_at),0) FROM deliveries WHERE channel_id=? AND key=?`, channelID, key).Scan(&at)
	return fromUnix(at), err
}

// PruneDeliveries drops history older than before.
func (s *Store) PruneDeliveries(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM deliveries WHERE created_at < ?`, before.Unix())
	return err
}
