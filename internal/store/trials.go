package store

import (
	"context"
	"time"
)

// Trial is a stack being tried (M21J).
type Trial struct {
	HostID    string    `json:"hostId"`
	Stack     string    `json:"stack"`
	StartedAt time.Time `json:"startedAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	MemLimit  string    `json:"memLimit"`
	CPUs      string    `json:"cpus"`
	// Stopped: the time ran out and Moorage stopped the stack (data stays).
	Stopped   bool   `json:"stopped"`
	CreatedBy string `json:"createdBy,omitempty"`
}

// SaveTrial adds or replaces a trial.
func (s *Store) SaveTrial(ctx context.Context, t Trial) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO trial_stacks (host_id, stack, started_at, expires_at, mem_limit, cpus, stopped, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, t.HostID, t.Stack, t.StartedAt.Unix(), t.ExpiresAt.Unix(), t.MemLimit, t.CPUs, t.Stopped, t.CreatedBy)
	return err
}

// Trials lists every trial, oldest first.
func (s *Store) Trials(ctx context.Context) ([]Trial, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT host_id, stack, started_at, expires_at, mem_limit, cpus, stopped, created_by
		FROM trial_stacks ORDER BY started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Trial{}
	for rows.Next() {
		var t Trial
		var start, end int64
		if err := rows.Scan(&t.HostID, &t.Stack, &start, &end, &t.MemLimit, &t.CPUs, &t.Stopped, &t.CreatedBy); err != nil {
			return nil, err
		}
		t.StartedAt, t.ExpiresAt = time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC()
		out = append(out, t)
	}
	return out, rows.Err()
}

// TrialOf returns the trial of a stack, ok=false when the stack isn't being tried.
func (s *Store) TrialOf(ctx context.Context, hostID, stack string) (Trial, bool, error) {
	all, err := s.Trials(ctx)
	if err != nil {
		return Trial{}, false, err
	}
	for _, t := range all {
		if t.HostID == hostID && t.Stack == stack {
			return t, true, nil
		}
	}
	return Trial{}, false, nil
}

// DeleteTrial ends a trial (Keep, Remove, or the stack is gone).
func (s *Store) DeleteTrial(ctx context.Context, hostID, stack string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM trial_stacks WHERE host_id = ? AND stack = ?`, hostID, stack)
	return err
}
