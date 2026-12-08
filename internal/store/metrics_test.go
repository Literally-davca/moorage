package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestMetricsRollup(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	old := now.Add(-10 * 24 * time.Hour)
	samples := []MetricSample{
		{HostID: "local", Stack: "web", TS: old, CPU: 10, Mem: 100},
		{HostID: "local", Stack: "web", TS: old.Add(5 * time.Minute), CPU: 30, Mem: 300},
		{HostID: "local", Stack: "web", TS: now.Add(-time.Hour), CPU: 50, Mem: 500},
		{HostID: "local", Stack: "", TS: now.Add(-time.Hour), MemPct: 40, DiskPct: 70},
	}
	if err := s.SaveMetricSamples(ctx, samples); err != nil {
		t.Fatal(err)
	}
	if err := s.RollupMetrics(ctx, now); err != nil {
		t.Fatal(err)
	}
	// the two old samples (>7d) rolled up into metric_1d; the recent one stays across 1m/15m/1h
	pts, err := s.MetricSeries(ctx, "local", "web", now.Add(-30*24*time.Hour), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 2 || pts[0].Mem != 200 || pts[0].MemMax != 300 || pts[0].CPUMax != 30 || pts[1].Mem != 500 {
		t.Fatalf("series = %+v", pts)
	}
	host, _ := s.MetricSeries(ctx, "local", "", now.Add(-24*time.Hour), time.Minute)
	if len(host) != 1 || host[0].MemPct != 40 || host[0].DiskPct != 70 {
		t.Fatalf("host series = %+v", host)
	}
	mem, _ := s.StacksMemory(ctx, "local", now.Add(-24*time.Hour), time.Hour)
	if len(mem["web"]) != 1 || mem["web"][0] != 500 {
		t.Fatalf("stacks memory = %v", mem)
	}
	if m, c, _ := s.StackMemoryMax(ctx, "local", "web", now.Add(-24*time.Hour)); m != 500 || c != 50 {
		t.Fatalf("max = %d, %v", m, c)
	}
}

func TestMetricsMigrationV37ToV38(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "moorage.db")
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// Build a schema at version 37 (pre-M23 metrics) with only the tables needed for v38 migration.
	if _, err := db.Exec(`
		CREATE TABLE schema_version (v INTEGER NOT NULL);
		INSERT INTO schema_version (v) VALUES (37);
		CREATE TABLE checks (id INTEGER PRIMARY KEY); -- altered by a later migration
		CREATE TABLE metric_samples (
			host_id TEXT NOT NULL,
			stack TEXT NOT NULL DEFAULT '',
			ts INTEGER NOT NULL,
			cpu REAL NOT NULL DEFAULT 0,
			mem INTEGER NOT NULL DEFAULT 0,
			mem_pct REAL NOT NULL DEFAULT 0,
			disk_pct REAL NOT NULL DEFAULT 0,
			PRIMARY KEY (host_id, stack, ts)
		);
		CREATE TABLE metric_hourly (
			host_id TEXT NOT NULL,
			stack TEXT NOT NULL DEFAULT '',
			hour INTEGER NOT NULL,
			cpu_avg REAL NOT NULL DEFAULT 0,
			cpu_max REAL NOT NULL DEFAULT 0,
			mem_avg INTEGER NOT NULL DEFAULT 0,
			mem_max INTEGER NOT NULL DEFAULT 0,
			mem_pct_avg REAL NOT NULL DEFAULT 0,
			mem_pct_max REAL NOT NULL DEFAULT 0,
			disk_pct_max REAL NOT NULL DEFAULT 0,
			PRIMARY KEY (host_id, stack, hour)
		);
		CREATE TABLE stack_update_policies (host_id TEXT NOT NULL, stack TEXT NOT NULL);`); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Minute)
	ts1m := now.Add(-30 * time.Minute).Unix()
	ts15m := now.Add(-6 * time.Hour).Truncate(15 * time.Minute).Unix()
	tsOldSample := now.Add(-3 * 24 * time.Hour).Truncate(time.Hour).Unix()
	hourOld := now.Add(-20*24*time.Hour).Truncate(24*time.Hour).Unix() / 3600

	for _, r := range []struct {
		ts  int64
		cpu float64
		mem int64
	}{
		{ts1m, 12, 1000},
		{ts15m, 20, 2000},
		{ts15m + 300, 40, 4000},
		{tsOldSample, 55, 5000},
	} {
		if _, err := db.Exec(`INSERT INTO metric_samples (host_id, stack, ts, cpu, mem) VALUES ('local', 'app', ?, ?, ?)`, r.ts, r.cpu, r.mem); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO metric_hourly (host_id, stack, hour, cpu_avg, cpu_max, mem_avg, mem_max) VALUES ('local', 'app', ?, 70, 95, 7000, 9000)`, hourOld); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()

	// Old tables must be gone.
	var oldCount int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('metric_samples', 'metric_hourly')`).Scan(&oldCount); err != nil {
		t.Fatal(err)
	}
	if oldCount != 0 {
		t.Fatalf("expected old metric tables dropped, found %d", oldCount)
	}

	// Verify 1m (last 2h), 15m (last 24h), 1h (last 7d), and 1d (last 365d) data preserved.
	s1m, err := s.MetricSeries(ctx, "local", "app", now.Add(-2*time.Hour), time.Minute)
	if err != nil || len(s1m) != 1 || s1m[0].Mem != 1000 {
		t.Fatalf("1m after migration = %+v, err=%v", s1m, err)
	}
	s15m, err := s.MetricSeries(ctx, "local", "app", now.Add(-24*time.Hour), 15*time.Minute)
	if err != nil || len(s15m) != 2 || s15m[0].Mem != 3000 || s15m[0].MemMax != 4000 {
		t.Fatalf("15m after migration = %+v, err=%v", s15m, err)
	}
	s1h, err := s.MetricSeries(ctx, "local", "app", now.Add(-7*24*time.Hour), time.Hour)
	if err != nil || len(s1h) < 3 {
		t.Fatalf("1h after migration = %+v, err=%v", s1h, err)
	}
	s1d, err := s.MetricSeries(ctx, "local", "app", now.Add(-30*24*time.Hour), 24*time.Hour)
	if err != nil || len(s1d) < 3 || s1d[0].Mem != 7000 || s1d[0].CPUMax != 95 {
		t.Fatalf("1d after migration = %+v, err=%v", s1d, err)
	}
}

func TestMetricsVariantERollupAndRetention(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 12, 20, 0, 0, time.UTC)

	samples := []MetricSample{
		// >365d -> should be purged completely
		{HostID: "local", Stack: "app", TS: now.Add(-370 * 24 * time.Hour), CPU: 1, Mem: 100},
		// 10d ago -> only survives in metric_1d
		{HostID: "local", Stack: "app", TS: now.Add(-10 * 24 * time.Hour), CPU: 10, Mem: 1000},
		// 3d ago -> survives in metric_1h and metric_1d
		{HostID: "local", Stack: "app", TS: now.Add(-3 * 24 * time.Hour), CPU: 20, Mem: 2000},
		// 5h ago -> survives in metric_15m, metric_1h, metric_1d
		{HostID: "local", Stack: "app", TS: now.Add(-5 * time.Hour), CPU: 30, Mem: 3000},
		// 20m ago (12:00, closed 15m bucket inside 2h) -> in metric_1m and rolled into metric_15m
		{HostID: "local", Stack: "app", TS: now.Add(-20 * time.Minute), CPU: 40, Mem: 4000},
		{HostID: "local", Stack: "app", TS: now.Add(-18 * time.Minute), CPU: 60, Mem: 6000},
		// 2m ago (12:18, open 15m bucket) -> ONLY in metric_1m until 12:30
		{HostID: "local", Stack: "app", TS: now.Add(-2 * time.Minute), CPU: 80, Mem: 8000},
	}
	if err := s.SaveMetricSamples(ctx, samples); err != nil {
		t.Fatal(err)
	}
	if err := s.RollupMetrics(ctx, now); err != nil {
		t.Fatal(err)
	}

	count := func(tbl string) int {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM ` + tbl).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count("metric_1m"); n != 3 {
		t.Fatalf("metric_1m count = %d, want 3 (2 closed + 1 open within 2h)", n)
	}
	if n := count("metric_15m"); n != 2 {
		t.Fatalf("metric_15m count = %d, want 2 (-5h and 12:00)", n)
	}
	if n := count("metric_1h"); n != 2 {
		t.Fatalf("metric_1h count = %d, want 2 (-3d and -5h)", n)
	}
	if n := count("metric_1d"); n != 2 {
		t.Fatalf("metric_1d count = %d, want 2 (-10d and -3d; -370d pruned)", n)
	}

	// Open 15m bucket (12:18) must appear in 15m series without double-counting the closed 12:00 bucket.
	pts15, err := s.MetricSeries(ctx, "local", "app", now.Add(-24*time.Hour), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts15) != 3 {
		t.Fatalf("15m points = %+v, want 3 (-5h, 12:00 closed, 12:15 open)", pts15)
	}
	if pts15[1].Mem != 5000 || pts15[1].MemMax != 6000 || pts15[2].Mem != 8000 {
		t.Fatalf("15m values unexpected: %+v", pts15)
	}

	// DeleteStackMetrics clears all 4 tables.
	if err := s.DeleteStackMetrics(ctx, "local", "app"); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"metric_1m", "metric_15m", "metric_1h", "metric_1d"} {
		if n := count(tbl); n != 0 {
			t.Fatalf("%s still has %d rows after delete", tbl, n)
		}
	}
}
