package monitor

import (
	"context"
	"strings"
	"testing"
	"time"

	"moorage/internal/notify"
	"moorage/internal/store"
)

func TestMonthlyReport(t *testing.T) {
	m, st, _ := newTestMonitor(t)
	ctx := context.Background()
	chID, _ := st.SaveChannel(ctx, store.Channel{Name: "mail", Kind: "webhook", Config: `{"url":"https://example.com"}`, Enabled: true})
	id, err := st.SaveCheck(ctx, store.Check{Name: "web | main", Kind: KindHTTP, Target: "https://example.com", Interval: 60, Timeout: 10, Retries: 1, Settings: "{}", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCheck(ctx, store.Check{Name: "new", Kind: KindHTTP, Target: "https://example.org", Interval: 60, Timeout: 10, Retries: 1, Settings: "{}", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	april := time.Date(2026, 4, 10, 12, 0, 0, 0, time.Local)
	for i, status := range []string{StatusUp, StatusUp, StatusUp, StatusDown} {
		if err := st.AddResult(ctx, store.Result{CheckID: id, TS: april.Add(time.Duration(i) * time.Minute), Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	// an outage that began in March counts only from 1 April
	in, _ := st.OpenIncident(ctx, id, time.Date(2026, 3, 31, 23, 0, 0, 0, time.Local), "timeout", "{}")
	if err := st.CloseIncident(ctx, in, time.Date(2026, 4, 1, 1, 0, 0, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 5, 3, 8, 0, 0, 0, time.Local)
	r, err := m.BuildReport(ctx, "2026-04", now)
	if err != nil || len(r.Checks) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	md := r.Markdown()
	for _, want := range []string{`web \| main | 75.00 % | 1 | `, "| new | no data | 0 |", "timeout"} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in\n%s", want, md)
		}
	}
	for _, c := range r.Checks {
		if c.Name != "new" && c.DownSeconds != 3600 {
			t.Errorf("down %d s", c.DownSeconds)
		}
	}
	if _, err := m.BuildReport(ctx, "2026-07", now); err == nil {
		t.Error("a future month was accepted")
	}

	var sent []string
	m.send = func(_ context.Context, _ store.Channel, msg notify.Message) error {
		sent = append(sent, msg.Title)
		return nil
	}
	if err := m.SetReportChannel(ctx, chID, april); err != nil {
		t.Fatal(err)
	}
	m.sendReport(ctx, april.Add(time.Hour))
	if len(sent) != 0 {
		t.Fatalf("sent right after turning on: %v", sent)
	}
	m.sendReport(ctx, now) // the hub was off on 1 May
	m.sendReport(ctx, now.Add(time.Hour))
	if len(sent) != 1 || sent[0] != "Availability report 2026-04" {
		t.Fatalf("%v", sent)
	}
}
