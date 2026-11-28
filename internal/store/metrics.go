package store

import (
	"context"
	"time"
)

// MetricSample is one 5-minute sample (M21I). Stack "" is the host itself.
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

// MetricRawDays is how long the 5-minute samples are kept before they become hourly.
const MetricRawDays = 7

// SaveMetricSamples stores a round of samples.
func (s *Store) SaveMetricSamples(ctx context.Context, samples []MetricSample) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range samples {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO metric_samples (host_id, stack, ts, cpu, mem, mem_pct, disk_pct)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, m.HostID, m.Stack, m.TS.Unix(), m.CPU, m.Mem, m.MemPct, m.DiskPct); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MetricSeries returns a host's (stack "") or a stack's series since the given time, in
// buckets of bucket (raw samples when bucket is 5 min or less). Older data comes from the
// hourly summaries, so a bucket shorter than an hour only makes sense within 7 days.
func (s *Store) MetricSeries(ctx context.Context, hostID, stack string, since time.Time, bucket time.Duration) ([]MetricPoint, error) {
	b := int64(bucket / time.Second)
	if b < 300 {
		b = 300
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT t, AVG(cpu), MAX(cpu_max), CAST(AVG(mem) AS INTEGER), MAX(mem_max), AVG(mem_pct), MAX(mem_pct_max), MAX(disk_pct) FROM (
			SELECT (ts / ?) * ? AS t, cpu, cpu AS cpu_max, mem, mem AS mem_max, mem_pct, mem_pct AS mem_pct_max, disk_pct
			FROM metric_samples WHERE host_id = ? AND stack = ? AND ts >= ?
			UNION ALL
			SELECT ((hour * 3600) / ?) * ?, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max
			FROM metric_hourly WHERE host_id = ? AND stack = ? AND hour * 3600 >= ?
		) GROUP BY t ORDER BY t`,
		b, b, hostID, stack, since.Unix(), b, b, hostID, stack, since.Unix())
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
// curve on Home), in buckets of bucket.
func (s *Store) StacksMemory(ctx context.Context, hostID string, since time.Time, bucket time.Duration) (map[string][]int64, error) {
	b := int64(bucket / time.Second)
	if b < 300 {
		b = 300
	}
	rows, err := s.db.QueryContext(ctx, `SELECT stack, (ts / ?) * ? AS t, CAST(AVG(mem) AS INTEGER) FROM metric_samples
		WHERE host_id = ? AND stack != '' AND ts >= ? GROUP BY stack, t ORDER BY stack, t`, b, b, hostID, since.Unix())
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

// StackMemoryMax is the highest memory sample of a stack since the given time (M21J).
func (s *Store) StackMemoryMax(ctx context.Context, hostID, stack string, since time.Time) (int64, float64, error) {
	var mem int64
	var cpu float64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(mem), 0), COALESCE(MAX(cpu), 0) FROM metric_samples
		WHERE host_id = ? AND stack = ? AND ts >= ?`, hostID, stack, since.Unix()).Scan(&mem, &cpu)
	return mem, cpu, err
}

// RollupMetrics turns samples older than MetricRawDays into hourly summaries and drops
// summaries older than a year.
func (s *Store) RollupMetrics(ctx context.Context, now time.Time) error {
	cut := now.Add(-MetricRawDays * 24 * time.Hour).Truncate(time.Hour).Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO metric_hourly
		(host_id, stack, hour, cpu_avg, cpu_max, mem_avg, mem_max, mem_pct_avg, mem_pct_max, disk_pct_max)
		SELECT host_id, stack, ts / 3600, AVG(cpu), MAX(cpu), CAST(AVG(mem) AS INTEGER), MAX(mem), AVG(mem_pct), MAX(mem_pct), MAX(disk_pct)
		FROM metric_samples WHERE ts < ? GROUP BY host_id, stack, ts / 3600`, cut); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM metric_samples WHERE ts < ?`, cut); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM metric_hourly WHERE hour < ?`, now.Add(-365*24*time.Hour).Unix()/3600); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteStackMetrics forgets a stack's history (stack deleted or moved, M21K).
func (s *Store) DeleteStackMetrics(ctx context.Context, hostID, stack string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM metric_samples WHERE host_id = ? AND stack = ?`, hostID, stack); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM metric_hourly WHERE host_id = ? AND stack = ?`, hostID, stack)
	return err
}
