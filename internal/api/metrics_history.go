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
// host header, and CPU and memory of each running stack and its services. Host CPU and
// network are counters, so they need two rounds.
// Data is kept in tiered tables: 1m (2h), 15m (24h), 1h (7d), 1d (365d).

const (
	metricsEvery  = time.Minute
	rollupEvery   = 15 * time.Minute
	sampleWorkers = 8
)

// hostCounters is the previous reading of a host's counters.
type hostCounters struct {
	at                              time.Time
	cpuBusy, cpuTotal, netRx, netTx uint64
	containers                      map[string][2]uint64 // id -> received, sent
}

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
		prev := s.metricPrev[e.ID]
		cur := &hostCounters{at: time.Now(), containers: map[string][2]uint64{}}
		var ctrRx, ctrTx uint64 // traffic of the containers since the previous round
		hostNet := false
		if res := h.Info(hctx).Resources; res != nil {
			cur.cpuBusy, cur.cpuTotal, cur.netRx, cur.netTx = res.CPUBusy, res.CPUTotal, res.NetRx, res.NetTx
			hostNet = res.NetRx > 0 || res.NetTx > 0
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
							services := map[string]*store.MetricSample{}
							for _, x := range stats {
								m.CPU += x.CPU
								m.Mem += int64(x.MemUsed)
								if x.Service == "" {
									continue // an older agent
								}
								sv := services[x.Service]
								if sv == nil {
									sv = &store.MetricSample{HostID: e.ID, Stack: st.Name + "/" + x.Service, TS: at}
									services[x.Service] = sv
								}
								sv.CPU += x.CPU
								sv.Mem += int64(x.MemUsed)
							}
							mu.Lock()
							samples = append(samples, m)
							for _, sv := range services {
								samples = append(samples, *sv)
							}
							for _, x := range stats {
								if x.NetRx == 0 && x.NetTx == 0 {
									continue
								}
								cur.containers[x.ID] = [2]uint64{x.NetRx, x.NetTx}
								if prev != nil {
									if old, ok := prev.containers[x.ID]; ok && x.NetRx >= old[0] && x.NetTx >= old[1] {
										ctrRx, ctrTx = ctrRx+x.NetRx-old[0], ctrTx+x.NetTx-old[1]
									}
								}
							}
							mu.Unlock()
						}
					}()
				}
				wg.Wait()
			}
		}
		cancel()
		if s.metricPrev == nil {
			s.metricPrev = map[string]*hostCounters{}
		}
		s.metricPrev[e.ID] = cur
		samples = append(samples, rateSamples(e.ID, at, prev, cur, hostNet, ctrRx, ctrTx)...)
		if len(samples) > 0 {
			_ = s.store.SaveMetricSamples(ctx, samples)
		}
	}
}

// rateSamples turns two readings into the host's CPU and network series. A host that
// sends no counters (an older agent) gets no series at all rather than zeros.
func rateSamples(hostID string, at time.Time, prev, cur *hostCounters, hostNet bool, ctrRx, ctrTx uint64) []store.MetricSample {
	if prev == nil {
		return nil
	}
	secs := cur.at.Sub(prev.at).Seconds()
	if secs <= 0 || secs > 10*metricsEvery.Seconds() {
		return nil // the host was away
	}
	var out []store.MetricSample
	if prev.cpuTotal > 0 && cur.cpuTotal > prev.cpuTotal && cur.cpuBusy >= prev.cpuBusy {
		out = append(out, store.MetricSample{HostID: hostID, Stack: "/cpu", TS: at,
			CPU: 100 * float64(cur.cpuBusy-prev.cpuBusy) / float64(cur.cpuTotal-prev.cpuTotal)})
	}
	net := func(key string, rx, tx uint64) {
		out = append(out, store.MetricSample{HostID: hostID, Stack: key, TS: at, Mem: int64(float64(rx) / secs), CPU: float64(tx) / secs})
	}
	switch {
	case hostNet && (prev.netRx > 0 || prev.netTx > 0) && cur.netRx >= prev.netRx && cur.netTx >= prev.netTx:
		net("/net", cur.netRx-prev.netRx, cur.netTx-prev.netTx)
	case !hostNet && len(cur.containers) > 0 && len(prev.containers) > 0:
		net("/ctrnet", ctrRx, ctrTx)
	}
	return out
}

// metricRanges: the chart ranges and their Variant E bucket sizes (60, 96, 168, 30, 365 points).
var metricRanges = map[string]struct{ span, bucket time.Duration }{
	"1h":  {time.Hour, time.Minute},
	"24h": {24 * time.Hour, 15 * time.Minute},
	"7d":  {7 * 24 * time.Hour, time.Hour},
	"30d": {30 * 24 * time.Hour, 24 * time.Hour},
	"1y":  {365 * 24 * time.Hour, 24 * time.Hour},
}

// metricSeries: GET /api/hosts/{host}/metrics?range=24h[&stack=name[&service=name]][&series=cpu|net].
// Without stack it's the host (memory and disk in percent, or its CPU or network); with
// stack the CPU and memory of the stack or of one service. "containers" says that the
// network series is the containers' traffic because the host's own isn't visible.
func (s *Server) metricSeries(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.hostOf(w, r, false); !ok {
		return
	}
	q := r.URL.Query()
	rg, ok := metricRanges[q.Get("range")]
	if !ok {
		rg = metricRanges["24h"]
	}
	keys := []string{q.Get("stack")}
	switch {
	case q.Get("stack") != "" && q.Get("service") != "":
		keys = []string{q.Get("stack") + "/" + q.Get("service")}
	case q.Get("series") == "cpu":
		keys = []string{"/cpu"}
	case q.Get("series") == "net":
		keys = []string{"/net", "/ctrnet"}
	}
	var pts []store.MetricPoint
	var used string
	for _, key := range keys {
		var err error
		used = key
		if pts, err = s.store.MetricSeries(r.Context(), r.PathValue("host"), key, time.Now().Add(-rg.span), rg.bucket); err != nil {
			s.engErr(w, err)
			return
		}
		if len(pts) > 0 {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"points": pts, "bucket": int(rg.bucket / time.Second), "containers": used == "/ctrnet" && len(pts) > 0})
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
