package api

import (
	"context"
	"net/http"
	"time"

	"moorage/internal/store"
)

// ---- resource history (M21I) ------------------------------------------------------------
//
// Every 5 min the hub samples each connected host: memory and the fullest disk from the
// host header, and the summed CPU and memory of each running stack (the same stats the
// stack page shows). Samples are kept 7 days, hourly summaries a year. Grafana and
// /metrics stay for detailed metrics.

const metricsEvery = 5 * time.Minute

// StartMetrics runs the sampler until ctx ends.
func (s *Server) StartMetrics(ctx context.Context) {
	go func() {
		// first round shortly after start, then on the 5-minute grid
		t := time.NewTimer(time.Minute)
		defer t.Stop()
		lastRollup := time.Time{}
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				s.sampleMetrics(ctx, now.Truncate(metricsEvery))
				s.expireTrials(ctx, now) // M21J
				if now.Sub(lastRollup) >= time.Hour {
					_ = s.store.RollupMetrics(ctx, now)
					lastRollup = now
				}
				t.Reset(time.Until(now.Truncate(metricsEvery).Add(metricsEvery)))
			}
		}
	}()
}

func (s *Server) sampleMetrics(ctx context.Context, at time.Time) {
	if s.reg == nil || s.store == nil {
		return
	}
	entries, _ := s.reg.List(ctx)
	for _, e := range entries {
		if !e.Connected {
			continue
		}
		h, _, err := s.reg.Get(ctx, e.ID)
		if err != nil {
			continue
		}
		hctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		var samples []store.MetricSample
		if res := h.Info(hctx).Resources; res != nil {
			hs := store.MetricSample{HostID: e.ID, TS: at, MemPct: res.MemUsedPct}
			for _, d := range res.Disks {
				hs.DiskPct = max(hs.DiskPct, d.UsedPct)
			}
			samples = append(samples, hs)
		}
		stacks, err := h.ListStacks(hctx)
		if err == nil {
			for _, st := range stacks {
				if st.Running == 0 {
					continue
				}
				stats, err := h.Stats(hctx, st.Name)
				if err != nil || len(stats) == 0 {
					continue
				}
				m := store.MetricSample{HostID: e.ID, Stack: st.Name, TS: at}
				for _, x := range stats {
					m.CPU += x.CPU
					m.Mem += int64(x.MemUsed)
				}
				samples = append(samples, m)
			}
		}
		cancel()
		if len(samples) > 0 {
			_ = s.store.SaveMetricSamples(ctx, samples)
		}
	}
}

// metricRanges: the chart ranges and their bucket sizes (about 100–300 points each).
var metricRanges = map[string]struct{ span, bucket time.Duration }{
	"1h":  {time.Hour, 5 * time.Minute},
	"24h": {24 * time.Hour, 5 * time.Minute},
	"7d":  {7 * 24 * time.Hour, time.Hour},
	"30d": {30 * 24 * time.Hour, 4 * time.Hour},
	"1y":  {365 * 24 * time.Hour, 24 * time.Hour},
}

// metricSeries: GET /api/hosts/{host}/metrics?range=24h[&stack=name]. Without stack it's
// the host (memory and disk in percent); with stack the stack's CPU and memory.
func (s *Server) metricSeries(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.hostOf(w, r, false); !ok {
		return
	}
	rg, ok := metricRanges[r.URL.Query().Get("range")]
	if !ok {
		rg = metricRanges["24h"]
	}
	pts, err := s.store.MetricSeries(r.Context(), r.PathValue("host"), r.URL.Query().Get("stack"), time.Now().Add(-rg.span), rg.bucket)
	if err != nil {
		s.engErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"points": pts, "bucket": int(rg.bucket / time.Second)})
}

// stacksMemory: GET /api/hosts/{host}/metrics/stacks – each stack's memory over 24 h in
// hourly points, for the small curve on the Home tiles.
func (s *Server) stacksMemory(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.hostOf(w, r, false); !ok {
		return
	}
	m, err := s.store.StacksMemory(r.Context(), r.PathValue("host"), time.Now().Add(-24*time.Hour), time.Hour)
	if err != nil {
		s.engErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}
