package monitor

import (
	"context"
	"strings"
	"testing"
	"time"

	"moorage/internal/store"
)

func TestCronNext(t *testing.T) {
	prague, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		t.Skip("no time zone data")
	}
	at := func(s string) time.Time {
		v, _ := time.ParseInLocation("2006-01-02 15:04", s, prague)
		return v
	}
	for _, c := range []struct{ expr, from, want string }{
		{"0 3 * * *", "2026-01-10 02:59", "2026-01-10 03:00"},
		{"0 3 * * *", "2026-01-10 03:00", "2026-01-11 03:00"},
		{"*/15 * * * *", "2026-01-10 10:01", "2026-01-10 10:15"},
		{"30 6 * * 1-5", "2026-01-09 07:00", "2026-01-12 06:30"}, // Friday to Monday
		{"0 0 1 * 7", "2026-01-02 00:00", "2026-01-04 00:00"},    // either day field; 7 = Sunday
		{"0 12 29 2 *", "2026-01-01 00:00", "2028-02-29 12:00"},
		// 02:30 doesn't exist on 29 March 2026 and happens twice on 25 October 2026.
		{"30 2 * * *", "2026-03-28 03:00", "2026-03-30 02:30"},
	} {
		cr, err := ParseCron(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		if got := cr.Next(at(c.from)).Format("2006-01-02 15:04"); got != c.want {
			t.Errorf("%s after %s = %s, want %s", c.expr, c.from, got, c.want)
		}
	}
	cr, _ := ParseCron("30 2 * * *")
	first := cr.Next(at("2026-10-25 00:00"))
	if second := cr.Next(first); second.Format("2006-01-02") != "2026-10-26" {
		t.Errorf("the repeated hour fired twice: %s then %s", first, second)
	}
	for _, bad := range []string{"", "* * * *", "60 * * * *", "* * 31 2 *", "a * * * *", "*/0 * * * *", "5-1 * * * *"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPushDue(t *testing.T) {
	boot := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	c := store.Check{Interval: 3600, Settings: `{"grace":600,"maxRuntime":300}`}
	if due, _ := pushDue(c, store.PushState{}, time.Time{}, boot); !due.IsZero() {
		t.Fatalf("a check without a first ping has a deadline: %s", due)
	}
	last := boot.Add(time.Hour)
	if due, _ := pushDue(c, store.PushState{Last: last}, time.Time{}, boot); !due.Equal(last.Add(70 * time.Minute)) {
		t.Fatalf("interval + grace: %s", due)
	}
	// long overdue when the hub starts: wait for the post-boot grace first
	old := boot.Add(-24 * time.Hour)
	due, _ := pushDue(c, store.PushState{Last: old}, time.Time{}, boot)
	if !due.Equal(boot.Add(10 * time.Minute)) {
		t.Fatalf("post-boot grace: %s", due)
	}
	// once recorded, the next miss is a full interval later
	missed := due.Add(time.Second)
	if next, _ := pushDue(c, store.PushState{Last: old}, missed, boot); !next.Equal(missed.Add(time.Hour)) {
		t.Fatalf("repeat: %s", next)
	}
	// a started run has its own, shorter limit
	start := last.Add(time.Minute)
	due, msg := pushDue(c, store.PushState{Last: last, Started: start}, time.Time{}, boot)
	if !due.Equal(start.Add(5*time.Minute)) || !strings.Contains(msg, "did not finish") {
		t.Fatalf("max runtime: %s %q", due, msg)
	}
}

func TestPingStateMachine(t *testing.T) {
	m, st, _ := newTestMonitor(t)
	ctx := context.Background()
	id, err := st.SaveCheck(ctx, store.Check{Name: "backup", Kind: KindPush, Interval: 3600, Timeout: 10, Retries: 1, Settings: "{}", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := st.CheckByID(ctx, id)
	p, _ := st.PushState(ctx, id)
	if !strings.HasPrefix(p.Token, "push_") || len(p.Token) != 5+48 {
		t.Fatalf("token %q", p.Token)
	}
	if got, err := st.CheckByPushToken(ctx, p.Token); err != nil || got.ID != id {
		t.Fatalf("lookup by token: %v %v", got.ID, err)
	}
	now := time.Now()
	if err := m.Ping(ctx, c, Ping{}, now); err != nil {
		t.Fatal(err)
	}
	if s := m.State(id); s.Status != StatusUp {
		t.Fatalf("after a heartbeat: %s", s.Status)
	}
	if err := m.Ping(ctx, c, Ping{Start: true}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := m.Ping(ctx, c, Ping{Down: true, Msg: "tar failed", Body: strings.Repeat("x", 5000) + "disk full\x00"}, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	s := m.State(id)
	if s.Status != StatusDown || s.Last.Msg != "tar failed" || s.Last.LatencyMS != 2000 {
		t.Fatalf("after a failure: %+v %+v", s.Status, s.Last)
	}
	open, _ := st.OpenIncidents(ctx)
	if in := open[id]; !strings.Contains(in.Context, "disk full") {
		t.Fatalf("the job output isn't on the incident: %q", in.Context)
	}
	p, _ = st.PushState(ctx, id)
	if len(p.Body) > maxPushBody || !strings.HasSuffix(p.Body, "disk full") {
		t.Fatalf("stored output: %d bytes", len(p.Body))
	}
	for i := 0; ; i++ {
		if err := m.Ping(ctx, c, Ping{}, now.Add(4*time.Second)); err == ErrPingRate {
			break
		} else if i > pushPerMinute {
			t.Fatal("no rate limit")
		}
	}
	if m.State(id).Status != StatusUp {
		t.Fatal("did not recover")
	}
	// disabling forgets the heartbeat, so enabling waits for a first ping again
	c.Enabled = false
	if _, err := st.SaveCheck(ctx, c); err != nil {
		t.Fatal(err)
	}
	if p2, _ := st.PushState(ctx, id); !p2.Last.IsZero() || p2.Token != p.Token {
		t.Fatalf("after disabling: %+v", p2)
	}
}
