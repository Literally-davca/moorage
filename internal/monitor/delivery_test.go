package monitor

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"moorage/internal/notify"
	"moorage/internal/store"
)

func TestQuietAt(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 3, 29, h, m, 0, 0, time.Local) }
	night := notify.Config{QuietFrom: "22:00", QuietTo: "07:00"}
	for tm, want := range map[time.Time]bool{at(21, 59): false, at(22, 0): true, at(3, 0): true, at(6, 59): true, at(7, 0): false} {
		if night.QuietAt(tm) != want {
			t.Errorf("%s: %v", tm.Format("15:04"), !want)
		}
	}
	if (notify.Config{}).QuietAt(at(3, 0)) {
		t.Error("no window must never be quiet")
	}
}

func TestDeliveryRetriesQuietHoursAndReminders(t *testing.T) {
	m, st, _ := newTestMonitor(t)
	ctx := context.Background()
	var sent []notify.Message
	fail := true
	m.send = func(_ context.Context, ch store.Channel, msg notify.Message) error {
		if fail {
			return errors.New("post https://hooks.example/secret-token failed")
		}
		sent = append(sent, msg)
		return nil
	}
	chID, err := st.SaveChannel(ctx, store.Channel{Name: "hook", Kind: "webhook", Enabled: true,
		Config: `{"url":"https://hooks.example/secret-token","remindHours":2,"quietFrom":"22:00","quietTo":"07:00"}`})
	if err != nil {
		t.Fatal(err)
	}
	ch, _ := st.ChannelByID(ctx, chID)
	noon := time.Date(2026, 5, 4, 12, 0, 0, 0, time.Local)

	// a failure is stored without the secret and retried until it gets through
	if err := m.deliverOne(ctx, ch, notify.Message{Status: "down", Title: "web is down"}, sendOpts{}, noon); err == nil {
		t.Fatal("expected the first attempt to fail")
	}
	list, _ := st.Undelivered(ctx, 10)
	if len(list) != 1 || list[0].Status != "retry" || strings.Contains(list[0].Error, "secret-token") {
		t.Fatalf("%+v", list)
	}
	m.deliveryPass(ctx, noon.Add(30*time.Second))
	if list, _ = st.Undelivered(ctx, 10); list[0].Attempts != 1 {
		t.Fatalf("retried too early: %+v", list[0])
	}
	fail = false
	m.deliveryPass(ctx, noon.Add(2*time.Minute))
	if list, _ = st.Undelivered(ctx, 10); len(list) != 0 || len(sent) != 1 {
		t.Fatalf("not retried: %+v, %d sent", list, len(sent))
	}
	last, _ := st.LastDelivered(ctx)
	if !last[chID].Equal(noon.Add(2 * time.Minute)) {
		t.Fatalf("last delivered %v", last)
	}

	// at night non-critical alerts wait, critical ones don't
	night := time.Date(2026, 5, 4, 23, 0, 0, 0, time.Local)
	sent = nil
	for _, title := range []string{"a is down", "a is back"} {
		if err := m.deliverOne(ctx, ch, notify.Message{Title: title}, sendOpts{}, night); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.deliverOne(ctx, ch, notify.Message{Title: "db is down"}, sendOpts{critical: true}, night); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].Title != "db is down" {
		t.Fatalf("quiet hours: %+v", sent)
	}
	m.deliveryPass(ctx, night.Add(time.Hour))
	if len(sent) != 1 {
		t.Fatalf("summary came during the window: %+v", sent)
	}
	morning := time.Date(2026, 5, 5, 7, 0, 0, 0, time.Local)
	m.deliveryPass(ctx, morning)
	m.deliveryPass(ctx, morning.Add(time.Minute))
	if len(sent) != 2 || sent[1].Title != "While it was quiet: 2 alerts" || !strings.Contains(sent[1].Text, "a is back") {
		t.Fatalf("summary: %+v", sent)
	}

	// a lasting outage is repeated every two hours
	sent = nil
	m.states[7] = &state{status: StatusDown, incident: 3, downAt: noon, chk: &store.Check{ID: 7, Name: "web", Enabled: true, Channels: []int64{chID}, Settings: "{}"}}
	for _, after := range []time.Duration{time.Hour, 2 * time.Hour, 3 * time.Hour, 4 * time.Hour} {
		m.deliveryPass(ctx, noon.Add(after))
	}
	if len(sent) != 2 || sent[0].Title != "Still down: web" || !sent[0].Repeat {
		t.Fatalf("reminders: %+v", sent)
	}

	// removing the channel drops what is pending
	fail = true
	_ = m.deliverOne(ctx, ch, notify.Message{Title: "x"}, sendOpts{}, noon)
	if err := st.DeleteChannel(ctx, chID); err != nil {
		t.Fatal(err)
	}
	if list, _ = st.Undelivered(ctx, 10); len(list) != 0 {
		t.Fatalf("left behind: %+v", list)
	}
}
