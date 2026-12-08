package store

import (
	"context"
	"database/sql"
	"time"
)

// UptimeIn counts the results of a check in [from, to) and when the first one was.
func (s *Store) UptimeIn(ctx context.Context, checkID int64, from, to time.Time) (up, total int, first time.Time, err error) {
	var firstMS sql.NullInt64
	if err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(status = 'up'), 0), COUNT(*), MIN(ts) FROM check_results
		WHERE check_id = ? AND ts >= ? AND ts < ? AND status IN ('up', 'down', 'degraded')`, checkID, from.UnixMilli(), to.UnixMilli()).Scan(&up, &total, &firstMS); err != nil {
		return
	}
	if firstMS.Valid {
		first = time.UnixMilli(firstMS.Int64)
	}
	// older results live on as hourly summaries (each result is in one place only)
	var hu, ht int
	var hour sql.NullInt64
	if err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(up), 0), COALESCE(SUM(up + down + degraded), 0), MIN(hour) FROM check_results_hourly
		WHERE check_id = ? AND hour >= ? AND hour < ? AND up + down + degraded > 0`, checkID, from.Unix()/3600, to.Unix()/3600).Scan(&hu, &ht, &hour); err != nil {
		return
	}
	if hour.Valid && (first.IsZero() || time.Unix(hour.Int64*3600, 0).Before(first)) {
		first = time.Unix(hour.Int64*3600, 0)
	}
	return up + hu, total + ht, first, nil
}

// IncidentsBetween lists the incidents of a check that overlap [from, to), oldest first.
func (s *Store) IncidentsBetween(ctx context.Context, checkID int64, from, to time.Time) ([]Incident, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT started_at, COALESCE(ended_at, 0), cause FROM incidents
		WHERE check_id = ? AND started_at < ? AND (ended_at IS NULL OR ended_at > ?) ORDER BY started_at`, checkID, to.Unix(), from.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Incident
	for rows.Next() {
		var in Incident
		var started, ended int64
		if err := rows.Scan(&started, &ended, &in.Cause); err != nil {
			return nil, err
		}
		in.StartedAt = time.Unix(started, 0)
		if ended > 0 {
			in.EndedAt = time.Unix(ended, 0)
		}
		out = append(out, in)
	}
	return out, rows.Err()
}
