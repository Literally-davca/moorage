package store

import (
	"context"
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
	// the two old samples became one hourly row; the recent one stays raw
	pts, err := s.MetricSeries(ctx, "local", "web", now.Add(-30*24*time.Hour), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 2 || pts[0].Mem != 200 || pts[0].MemMax != 300 || pts[0].CPUMax != 30 || pts[1].Mem != 500 {
		t.Fatalf("series = %+v", pts)
	}
	host, _ := s.MetricSeries(ctx, "local", "", now.Add(-24*time.Hour), 5*time.Minute)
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
