package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"moorage/internal/engine"
	"moorage/internal/store"
)

// ---- resource history (M21I, M23 Variant E) ----------------------------------------------
//
// Every minute the hub samples each connected host: memory and the fullest disk from the
// host header, and the summed CPU and memory of each running stack concurrently.
// Data is kept in tiered tables: 1m (2h), 15m (24h), 1h (7d), 1d (365d).

const (
	metricsEvery  = time.Minute
	rollupEvery   = 15 * time.Minute
	sampleWorkers = 8
)

// StartMetrics runs the sampler until ctx ends.
func (s *Server) StartMetrics(ctx context.Context) {
	go func() {
		// first round shortly after start, then on the 1-minute grid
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
				if now.Sub(lastRollup) >= rollupEvery {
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
		hctx, cancel := context.WithTimeout(ctx, 50*time.Second)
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
			var running []engine.StackSummary
			for _, st := range stacks {
				if st.Running > 0 {
					running = append(running, st)
				}
			}
			if len(running) > 0 {
				ch := make(chan engine.StackSummary, len(running))
				for _, st := range running {
					ch <- st
				}
				close(ch)
				workers := min(sampleWorkers, len(running))
				var mu sync.Mutex
				var wg sync.WaitGroup
				wg.Add(workers)
				for range workers {
					go func() {
						defer wg.Done()
						for st := range ch {
							stats, err := h.Stats(hctx, st.Name)
							if err != nil || len(stats) == 0 {
								continue
							}
							m := store.MetricSample{HostID: e.ID, Stack: st.Name, TS: at}
							for _, x := range stats {
								m.CPU += x.CPU
								m.Mem += int64(x.MemUsed)
							}
							mu.Lock()
							samples = append(samples, m)
							mu.Unlock()
						}
					}()
				}
				wg.Wait()
			}
		}
		cancel()
		if len(samples) > 0 {
			_ = s.store.SaveMetricSamples(ctx, samples)
		}
	}
}

// metricRanges: the chart ranges and their Variant E bucket sizes (60, 96, 168, 30, 365 points).
var metricRanges = map[string]struct{ span, bucket time.Duration }{
	"1h":  {time.Hour, time.Minute},
	"24h": {24 * time.Hour, 15 * time.Minute},
	"7d":  {7 * 24 * time.Hour, time.Hour},
	"30d": {30 * 24 * time.Hour, 24 * time.Hour},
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
