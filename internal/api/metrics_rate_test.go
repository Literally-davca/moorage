package api

import (
	"testing"
	"time"
)

func TestRateSamples(t *testing.T) {
	at := time.Now()
	prev := &hostCounters{at: at, cpuBusy: 100, cpuTotal: 1000, netRx: 1000, netTx: 500}
	cur := &hostCounters{at: at.Add(time.Minute), cpuBusy: 400, cpuTotal: 2200, netRx: 61000, netTx: 6500}
	got := rateSamples("h", at, prev, cur, true, 0, 0)
	if len(got) != 2 || got[0].Stack != "/cpu" || got[0].CPU != 25 || got[1].Stack != "/net" || got[1].Mem != 1000 || got[1].CPU != 100 {
		t.Fatalf("host: %+v", got)
	}
	prev.containers, cur.containers = map[string][2]uint64{"a": {}}, map[string][2]uint64{"a": {}}
	if got := rateSamples("h", at, prev, cur, false, 600, 60); len(got) != 2 || got[1].Stack != "/ctrnet" || got[1].Mem != 10 {
		t.Fatalf("containers: %+v", got)
	}
	// an older agent sends no counters: no series, no zero line
	if got := rateSamples("h", at, &hostCounters{at: at}, &hostCounters{at: at.Add(time.Minute)}, false, 0, 0); len(got) != 0 {
		t.Fatalf("older agent: %+v", got)
	}
}
