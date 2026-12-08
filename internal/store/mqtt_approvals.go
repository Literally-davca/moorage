package store

import (
	"context"
	"time"
)

// HAApproval is a Home Assistant command waiting for an admin.
type HAApproval struct {
	ID      int64     `json:"id"`
	HostID  string    `json:"hostId"`
	Stack   string    `json:"stack"`
	Action  string    `json:"action"`
	Created time.Time `json:"createdAt"`
	Expires time.Time `json:"expiresAt"`
}

func (s *Store) haApprovals(ctx context.Context, where string, args ...any) ([]HAApproval, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, host_id, stack, action, created_at, expires_at FROM mqtt_approvals WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HAApproval
	for rows.Next() {
		var a HAApproval
		var created, expires int64
		if err := rows.Scan(&a.ID, &a.HostID, &a.Stack, &a.Action, &created, &expires); err != nil {
			return nil, err
		}
		a.Created, a.Expires = time.Unix(created, 0), time.Unix(expires, 0)
		out = append(out, a)
	}
	return out, rows.Err()
}

// QueueHAApproval stores a request unless the same one is already waiting.
func (s *Store) QueueHAApproval(ctx context.Context, a HAApproval) (bool, error) {
	// one statement, so two presses can't both insert
	res, err := s.db.ExecContext(ctx, `INSERT INTO mqtt_approvals (host_id, stack, action, status, created_at, expires_at)
		SELECT ?, ?, ?, 'pending', ?, ? WHERE NOT EXISTS (
			SELECT 1 FROM mqtt_approvals WHERE host_id = ? AND stack = ? AND action = ? AND status = 'pending' AND expires_at > ?)`,
		a.HostID, a.Stack, a.Action, a.Created.Unix(), a.Expires.Unix(), a.HostID, a.Stack, a.Action, a.Created.Unix())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// PendingHAApprovals lists the requests that can still be decided.
func (s *Store) PendingHAApprovals(ctx context.Context, now time.Time) ([]HAApproval, error) {
	return s.haApprovals(ctx, `status = 'pending' AND expires_at > ? ORDER BY id`, now.Unix())
}

// ExpireHAApprovals closes requests nobody decided in time, returns them and drops old rows.
func (s *Store) ExpireHAApprovals(ctx context.Context, now time.Time) ([]HAApproval, error) {
	old, err := s.haApprovals(ctx, `status = 'pending' AND expires_at <= ?`, now.Unix())
	if err != nil {
		return nil, err
	}
	var out []HAApproval
	for _, a := range old {
		res, err := s.db.ExecContext(ctx, `UPDATE mqtt_approvals SET status = 'expired' WHERE id = ? AND status = 'pending'`, a.ID)
		if err != nil {
			return out, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			out = append(out, a)
		}
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM mqtt_approvals WHERE created_at < ?`, now.Add(-30*24*time.Hour).Unix())
	return out, err
}

// DecideHAApproval moves a waiting, unexpired request to status. Only one caller wins.
func (s *Store) DecideHAApproval(ctx context.Context, id int64, status, by string, now time.Time) (HAApproval, bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE mqtt_approvals SET status = ?, decided_by = ? WHERE id = ? AND status = 'pending' AND expires_at > ?`,
		status, by, id, now.Unix())
	if err != nil {
		return HAApproval{}, false, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return HAApproval{}, false, err
	}
	list, err := s.haApprovals(ctx, `id = ?`, id)
	if err != nil || len(list) != 1 {
		return HAApproval{}, false, err
	}
	return list[0], true, nil
}
