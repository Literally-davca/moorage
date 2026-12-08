package store

import (
	"context"
	"time"
)

// MetricSample is one 1-minute sample (M23 Variant E). Stack "" is the host itself and
// "stack/service" one service. Two host series reuse the columns: "/cpu" (CPU = percent of
// the whole host) and "/net" or "/ctrnet" (Mem = received, CPU = sent, bytes per second).
type MetricSample struct {
	HostID  string
	Stack   string
	TS      time.Time
	CPU     float64 // percent of one core, summed over the stack's containers
	Mem     int64   // bytes, summed
	MemPct  float64 // host only
	DiskPct float64 // host only: the fullest file system
}

// MetricPoint is one point of a series: the average over the bucket and its maximum.
type MetricPoint struct {
	T         int64   `json:"t"` // unix seconds, start of the bucket
	CPU       float64 `json:"cpu"`
	CPUMax    float64 `json:"cpuMax"`
	Mem       int64   `json:"mem"`
	MemMax    int64   `json:"memMax"`
	MemPct    float64 `json:"memPct"`
	MemPctMax float64 `json:"memPctMax"`
	DiskPct   float64 `json:"diskPct"`
}

// Variant E retention windows per metric tier.
const (
	Metric1mRetention  = 2 * time.Hour
	Metric15mRetention = 24 * time.Hour
	Metric1hRetention  = 7 * 24 * time.Hour
	Metric1dRetention  = 365 * 24 * time.Hour
)

// SaveMetricSamples stores a round of 1-minute samples into metric_1m.
func (s *Store) SaveMetricSamples(ctx context.Context, samples []MetricSample) error {
	if len(samples) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO metric_1m
		(host_id, stack, ts, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, m := range samples {
		ts := (m.TS.Unix() / 60) * 60
		if _, err := stmt.ExecContext(ctx, m.HostID, m.Stack, ts, m.CPU, m.CPU, m.Mem, m.Mem, m.MemPct, m.MemPct, m.DiskPct); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MetricSeries returns a host's (stack "") or a stack's series since the given time, in
// buckets of bucket (1m minimum). It reads from the primary tier matching bucket plus
// unrolled newer buckets from finer tiers, falling back to coarser tiers when history is older
// than the primary tier's retention.
func (s *Store) MetricSeries(ctx context.Context, hostID, stack string, since time.Time, bucket time.Duration) ([]MetricPoint, error) {
	b := int64(bucket / time.Second)
	if b < 60 {
		b = 60
	}
	sinceUnix := since.Unix()

	var query string
	var args []any
	switch {
	case b < 900:
		// 1m tier + 15m/1h/1d fallback for older points if any exist within since.
		query = `
			SELECT t, AVG(cpu_avg), MAX(cpu_max), CAST(AVG(mem_avg) AS INTEGER), MAX(mem_max), AVG(mem_pct_avg), MAX(mem_pct_max), MAX(disk_pct_max) FROM (
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_1m WHERE host_id = ? AND stack = ? AND ts >= ?
				UNION ALL
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_15m m WHERE host_id = ? AND stack = ? AND ts >= ?
					AND NOT EXISTS (SELECT 1 FROM metric_1m f WHERE f.host_id = m.host_id AND f.stack = m.stack AND f.ts >= m.ts AND f.ts < m.ts + 900)
			) GROUP BY t ORDER BY t`
		args = []any{b, b, hostID, stack, sinceUnix, b, b, hostID, stack, sinceUnix}

	case b < 3600:
		// 15m tier + unrolled 1m + 1h fallback if since reaches before 15m retention.
		query = `
			SELECT t, AVG(cpu_avg), MAX(cpu_max), CAST(AVG(mem_avg) AS INTEGER), MAX(mem_max), AVG(mem_pct_avg), MAX(mem_pct_max), MAX(disk_pct_max) FROM (
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_15m WHERE host_id = ? AND stack = ? AND ts >= ?
				UNION ALL
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_1m m WHERE host_id = ? AND stack = ? AND ts >= ?
					AND NOT EXISTS (SELECT 1 FROM metric_15m c WHERE c.host_id = m.host_id AND c.stack = m.stack AND c.ts = (m.ts / 900) * 900)
				UNION ALL
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_1h h WHERE host_id = ? AND stack = ? AND ts >= ?
					AND NOT EXISTS (SELECT 1 FROM metric_15m c WHERE c.host_id = h.host_id AND c.stack = h.stack AND c.ts >= h.ts AND c.ts < h.ts + 3600)
					AND NOT EXISTS (SELECT 1 FROM metric_1m f WHERE f.host_id = h.host_id AND f.stack = h.stack AND f.ts >= h.ts AND f.ts < h.ts + 3600)
			) GROUP BY t ORDER BY t`
		args = []any{
			b, b, hostID, stack, sinceUnix,
			b, b, hostID, stack, sinceUnix,
			b, b, hostID, stack, sinceUnix,
		}

	case b < 86400:
		// 1h tier + unrolled 15m + unrolled 1m + 1d fallback for >7d history.
		query = `
			SELECT t, AVG(cpu_avg), MAX(cpu_max), CAST(AVG(mem_avg) AS INTEGER), MAX(mem_max), AVG(mem_pct_avg), MAX(mem_pct_max), MAX(disk_pct_max) FROM (
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_1h WHERE host_id = ? AND stack = ? AND ts >= ?
				UNION ALL
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_15m m WHERE host_id = ? AND stack = ? AND ts >= ?
					AND NOT EXISTS (SELECT 1 FROM metric_1h c WHERE c.host_id = m.host_id AND c.stack = m.stack AND c.ts = (m.ts / 3600) * 3600)
				UNION ALL
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_1m m WHERE host_id = ? AND stack = ? AND ts >= ?
					AND NOT EXISTS (SELECT 1 FROM metric_1h c WHERE c.host_id = m.host_id AND c.stack = m.stack AND c.ts = (m.ts / 3600) * 3600)
					AND NOT EXISTS (SELECT 1 FROM metric_15m c2 WHERE c2.host_id = m.host_id AND c2.stack = m.stack AND c2.ts = (m.ts / 900) * 900)
				UNION ALL
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_1d d WHERE host_id = ? AND stack = ? AND ts >= ?
					AND NOT EXISTS (SELECT 1 FROM metric_1h h WHERE h.host_id = d.host_id AND h.stack = d.stack AND h.ts >= d.ts AND h.ts < d.ts + 86400)
					AND NOT EXISTS (SELECT 1 FROM metric_15m q WHERE q.host_id = d.host_id AND q.stack = d.stack AND q.ts >= d.ts AND q.ts < d.ts + 86400)
					AND NOT EXISTS (SELECT 1 FROM metric_1m f WHERE f.host_id = d.host_id AND f.stack = d.stack AND f.ts >= d.ts AND f.ts < d.ts + 86400)
			) GROUP BY t ORDER BY t`
		args = []any{
			b, b, hostID, stack, sinceUnix,
			b, b, hostID, stack, sinceUnix,
			b, b, hostID, stack, sinceUnix,
			b, b, hostID, stack, sinceUnix,
		}

	default:
		// 1d tier + unrolled 1h + unrolled 15m + unrolled 1m.
		query = `
			SELECT t, AVG(cpu_avg), MAX(cpu_max), CAST(AVG(mem_avg) AS INTEGER), MAX(mem_max), AVG(mem_pct_avg), MAX(mem_pct_max), MAX(disk_pct_max) FROM (
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_1d WHERE host_id = ? AND stack = ? AND ts >= ?
				UNION ALL
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_1h m WHERE host_id = ? AND stack = ? AND ts >= ?
					AND NOT EXISTS (SELECT 1 FROM metric_1d c WHERE c.host_id = m.host_id AND c.stack = m.stack AND c.ts = (m.ts / 86400) * 86400)
				UNION ALL
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_15m m WHERE host_id = ? AND stack = ? AND ts >= ?
					AND NOT EXISTS (SELECT 1 FROM metric_1d c WHERE c.host_id = m.host_id AND c.stack = m.stack AND c.ts = (m.ts / 86400) * 86400)
					AND NOT EXISTS (SELECT 1 FROM metric_1h c2 WHERE c2.host_id = m.host_id AND c2.stack = m.stack AND c2.ts = (m.ts / 3600) * 3600)
				UNION ALL
				SELECT (ts / ?) * ? AS t, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
				FROM metric_1m m WHERE host_id = ? AND stack = ? AND ts >= ?
					AND NOT EXISTS (SELECT 1 FROM metric_1d c WHERE c.host_id = m.host_id AND c.stack = m.stack AND c.ts = (m.ts / 86400) * 86400)
					AND NOT EXISTS (SELECT 1 FROM metric_1h c2 WHERE c2.host_id = m.host_id AND c2.stack = m.stack AND c2.ts = (m.ts / 3600) * 3600)
					AND NOT EXISTS (SELECT 1 FROM metric_15m c3 WHERE c3.host_id = m.host_id AND c3.stack = m.stack AND c3.ts = (m.ts / 900) * 900)
			) GROUP BY t ORDER BY t`
		args = []any{
			b, b, hostID, stack, sinceUnix,
			b, b, hostID, stack, sinceUnix,
			b, b, hostID, stack, sinceUnix,
			b, b, hostID, stack, sinceUnix,
		}
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MetricPoint{}
	for rows.Next() {
		var p MetricPoint
		if err := rows.Scan(&p.T, &p.CPU, &p.CPUMax, &p.Mem, &p.MemMax, &p.MemPct, &p.MemPctMax, &p.DiskPct); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// StacksMemory returns the memory series of every stack of a host (for the small "RAM 24 h"
// curve on Home), in buckets of bucket. Uses metric_1h plus unrolled metric_15m and metric_1m.
func (s *Store) StacksMemory(ctx context.Context, hostID string, since time.Time, bucket time.Duration) (map[string][]int64, error) {
	b := int64(bucket / time.Second)
	if b < 60 {
		b = 60
	}
	sinceUnix := since.Unix()
	rows, err := s.db.QueryContext(ctx, `
		SELECT stack, t, CAST(AVG(mem_avg) AS INTEGER) FROM (
			SELECT stack, (ts / ?) * ? AS t, mem_avg
			FROM metric_1h WHERE host_id = ? AND stack != '' AND instr(stack, '/') = 0 AND ts >= ?
			UNION ALL
			SELECT m.stack, (m.ts / ?) * ? AS t, m.mem_avg
			FROM metric_15m m WHERE m.host_id = ? AND m.stack != '' AND instr(m.stack, '/') = 0 AND m.ts >= ?
				AND NOT EXISTS (SELECT 1 FROM metric_1h c WHERE c.host_id = m.host_id AND c.stack = m.stack AND c.ts = (m.ts / 3600) * 3600)
			UNION ALL
			SELECT m.stack, (m.ts / ?) * ? AS t, m.mem_avg
			FROM metric_1m m WHERE m.host_id = ? AND m.stack != '' AND instr(m.stack, '/') = 0 AND m.ts >= ?
				AND NOT EXISTS (SELECT 1 FROM metric_1h c WHERE c.host_id = m.host_id AND c.stack = m.stack AND c.ts = (m.ts / 3600) * 3600)
				AND NOT EXISTS (SELECT 1 FROM metric_15m c2 WHERE c2.host_id = m.host_id AND c2.stack = m.stack AND c2.ts = (m.ts / 900) * 900)
		) GROUP BY stack, t ORDER BY stack, t`,
		b, b, hostID, sinceUnix,
		b, b, hostID, sinceUnix,
		b, b, hostID, sinceUnix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]int64{}
	for rows.Next() {
		var st string
		var t, mem int64
		if err := rows.Scan(&st, &t, &mem); err != nil {
			return nil, err
		}
		out[st] = append(out[st], mem)
	}
	return out, rows.Err()
}

// StackMemoryMax is the highest memory and CPU sample of a stack since the given time across all tiers.
func (s *Store) StackMemoryMax(ctx context.Context, hostID, stack string, since time.Time) (int64, float64, error) {
	sinceUnix := since.Unix()
	var mem int64
	var cpu float64
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(MAX(mem_max), 0), COALESCE(MAX(cpu_max), 0) FROM (
			SELECT mem_max, cpu_max FROM metric_1m  WHERE host_id = ? AND stack = ? AND ts >= ?
			UNION ALL
			SELECT mem_max, cpu_max FROM metric_15m WHERE host_id = ? AND stack = ? AND ts >= ?
			UNION ALL
			SELECT mem_max, cpu_max FROM metric_1h  WHERE host_id = ? AND stack = ? AND ts >= ?
			UNION ALL
			SELECT mem_max, cpu_max FROM metric_1d  WHERE host_id = ? AND stack = ? AND ts >= ?
		)`,
		hostID, stack, sinceUnix,
		hostID, stack, sinceUnix,
		hostID, stack, sinceUnix,
		hostID, stack, sinceUnix,
	).Scan(&mem, &cpu)
	return mem, cpu, err
}

// RollupMetrics rolls closed finer buckets into coarser tiers (1m -> 15m -> 1h -> 1d)
// and enforces Variant E retention limits (2h, 24h, 7d, 365d).
func (s *Store) RollupMetrics(ctx context.Context, now time.Time) error {
	now = now.UTC()
	cut15 := now.Truncate(15 * time.Minute).Unix()
	cut1h := now.Truncate(time.Hour).Unix()
	cut1d := now.Truncate(24 * time.Hour).Unix()

	prune1m := now.Add(-Metric1mRetention).Truncate(15 * time.Minute).Unix()
	prune15m := now.Add(-Metric15mRetention).Truncate(time.Hour).Unix()
	prune1h := now.Add(-Metric1hRetention).Truncate(24 * time.Hour).Unix()
	prune1d := now.Add(-Metric1dRetention).Truncate(24 * time.Hour).Unix()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO metric_15m
		(host_id, stack, ts, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max)
		SELECT host_id, stack, (ts / 900) * 900, AVG(cpu_avg), MAX(cpu_max), CAST(AVG(mem_avg) AS INTEGER), MAX(mem_max), AVG(mem_pct_avg), MAX(mem_pct_max), MAX(disk_pct_max)
		FROM metric_1m WHERE ts < ? GROUP BY host_id, stack, (ts / 900) * 900`, cut15); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO metric_1h
		(host_id, stack, ts, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max)
		SELECT host_id, stack, (ts / 3600) * 3600, AVG(cpu_avg), MAX(cpu_max), CAST(AVG(mem_avg) AS INTEGER), MAX(mem_max), AVG(mem_pct_avg), MAX(mem_pct_max), MAX(disk_pct_max)
		FROM metric_15m WHERE ts < ? GROUP BY host_id, stack, (ts / 3600) * 3600`, cut1h); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO metric_1d
		(host_id, stack, ts, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max)
		SELECT host_id, stack, (ts / 86400) * 86400, AVG(cpu_avg), MAX(cpu_max), CAST(AVG(mem_avg) AS INTEGER), MAX(mem_max), AVG(mem_pct_avg), MAX(mem_pct_max), MAX(disk_pct_max)
		FROM metric_1h WHERE ts < ? GROUP BY host_id, stack, (ts / 86400) * 86400`, cut1d); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM metric_1m WHERE ts < ?`, prune1m); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM metric_15m WHERE ts < ?`, prune15m); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM metric_1h WHERE ts < ?`, prune1h); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM metric_1d WHERE ts < ?`, prune1d); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteStackMetrics forgets a stack's history across all metric tiers (stack deleted or moved, M21K).
func (s *Store) DeleteStackMetrics(ctx context.Context, hostID, stack string) error {
	for _, tbl := range []string{"metric_1m", "metric_15m", "metric_1h", "metric_1d"} {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM `+tbl+` WHERE host_id = ? AND (stack = ? OR substr(stack, 1, ?) = ?)`,
			hostID, stack, len(stack)+1, stack+"/"); err != nil {
			return err
		}
	}
	return nil
}
