package api

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"moorage/internal/auth"
	"moorage/internal/config"
	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/store"
)

type metricsMockHost struct {
	host.Host
	info   engine.HostInfo
	stacks []engine.StackSummary
	stats  map[string][]engine.Stat
	calls  atomic.Int32
}

func (m *metricsMockHost) Info(context.Context) engine.HostInfo { return m.info }
func (m *metricsMockHost) ListStacks(context.Context) ([]engine.StackSummary, error) {
	return m.stacks, nil
}
func (m *metricsMockHost) Stats(_ context.Context, stack string) ([]engine.Stat, error) {
	m.calls.Add(1)
	return m.stats[stack], nil
}

func TestMetricRangesPointCounts(t *testing.T) {
	want := map[string]int{
		"1h":  60,
		"24h": 96,
		"7d":  168,
		"30d": 30,
		"1y":  365,
	}
	for name, expected := range want {
		rg, ok := metricRanges[name]
		if !ok {
			t.Fatalf("missing metricRange %q", name)
		}
		got := int(rg.span / rg.bucket)
		if got != expected {
			t.Fatalf("range %q = %d points (%s / %s), want %d", name, got, rg.span, rg.bucket, expected)
		}
	}
	if metricsEvery != time.Minute {
		t.Fatalf("metricsEvery = %v, want 1m", metricsEvery)
	}
}

func TestSampleMetricsConcurrentStacks(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, err := auth.New(db, log)
	if err != nil {
		t.Fatal(err)
	}
	mh := &metricsMockHost{
		info: engine.HostInfo{
			Resources: &engine.HostResources{
				MemUsedPct: 48.5,
				Disks:      []engine.DiskUse{{Path: "/", UsedPct: 62.0}, {Path: "/data", UsedPct: 81.0}},
			},
		},
		stacks: []engine.StackSummary{
			{Name: "web", Running: 2},
			{Name: "db", Running: 1},
			{Name: "idle", Running: 0},
		},
		stats: map[string][]engine.Stat{
			"web": {{ID: "c1", CPU: 12.5, MemUsed: 200}, {ID: "c2", CPU: 7.5, MemUsed: 300}},
			"db":  {{ID: "c3", CPU: 25.0, MemUsed: 1000}},
		},
	}
	reg := host.NewRegistry(mh, "hub", false, db)
	srv := New(config.Config{}, a, db, reg, nil, nil, log, "test")

	at := time.Now().UTC().Truncate(time.Minute)
	srv.sampleMetrics(context.Background(), at)

	if mh.calls.Load() != 2 {
		t.Fatalf("expected 2 stats calls for running stacks, got %d", mh.calls.Load())
	}
	ctx := context.Background()
	hostPts, err := db.MetricSeries(ctx, "local", "", at.Add(-time.Hour), time.Minute)
	if err != nil || len(hostPts) != 1 {
		t.Fatalf("hostPts = %+v, err=%v", hostPts, err)
	}
	if hostPts[0].MemPct != 48.5 || hostPts[0].DiskPct != 81.0 {
		t.Fatalf("unexpected host sample: %+v", hostPts[0])
	}
	webPts, err := db.MetricSeries(ctx, "local", "web", at.Add(-time.Hour), time.Minute)
	if err != nil || len(webPts) != 1 || webPts[0].CPU != 20.0 || webPts[0].Mem != 500 {
		t.Fatalf("webPts = %+v, err=%v", webPts, err)
	}
}
