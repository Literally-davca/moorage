package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"moorage/internal/notify"
	"moorage/internal/store"
)

// Every alert to a channel goes through here: quiet hours, history and retries.

// retryDelays are the waits after a failed delivery; after the last one it is given up.
var retryDelays = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute}

const deliveryHistory = 30 * 24 * time.Hour

type sendOpts struct {
	critical bool   // passes quiet hours
	key      string // reminders: which outage
}

// Deliver sends msg to ch. During the channel's quiet hours a non-critical message is kept
// for the summary; a failed one is recorded and tried again. The returned error is that of
// the first attempt: the caller only logs it.
func (m *Monitor) Deliver(ctx context.Context, ch store.Channel, msg notify.Message, critical bool) error {
	return m.deliverOne(ctx, ch, msg, sendOpts{critical: critical}, time.Now())
}

type storedMessage struct {
	Message notify.Message `json:"message"`
	Repeat  bool           `json:"repeat,omitempty"`
}

func encodeMessage(msg notify.Message) string {
	b, _ := json.Marshal(storedMessage{msg, msg.Repeat})
	return string(b)
}

func channelConfig(ch store.Channel) notify.Config {
	var cfg notify.Config
	json.Unmarshal([]byte(ch.Config), &cfg) //nolint:errcheck // a broken config fails at send
	return cfg
}

// redact keeps tokens and webhook addresses out of the stored error.
func redact(ch store.Channel, err error) string {
	s := err.Error()
	cfg := channelConfig(ch)
	for _, secret := range []string{cfg.URL, cfg.Token, cfg.Password} {
		if len(secret) > 3 {
			s = strings.ReplaceAll(s, secret, "…")
		}
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func (m *Monitor) deliverOne(ctx context.Context, ch store.Channel, msg notify.Message, o sendOpts, now time.Time) error {
	d := store.Delivery{ChannelID: ch.ID, Created: now, Updated: now, Critical: o.critical, Key: o.key, Title: msg.Title}
	if !o.critical && channelConfig(ch).QuietAt(now) {
		d.Status, d.Payload = "held", encodeMessage(msg)
		return m.st.AddDelivery(ctx, d)
	}
	err := m.send(ctx, ch, msg)
	m.countAlert(ch.Kind, err == nil)
	d.Status, d.Attempts = "sent", 1
	if err != nil {
		d.Status, d.Error, d.Next, d.Payload = "retry", redact(ch, err), now.Add(retryDelays[0]), encodeMessage(msg)
	}
	if serr := m.st.AddDelivery(context.WithoutCancel(ctx), d); serr != nil {
		m.log.Warn("record delivery", "channel", ch.Name, "err", serr)
	}
	return err
}

func (m *Monitor) deliveryLoop(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			m.deliveryPass(ctx, now)
		}
	}
}

// deliveryPass sends summaries of ended quiet windows, retries and reminders.
func (m *Monitor) deliveryPass(ctx context.Context, now time.Time) {
	list, err := m.st.Channels(ctx)
	if err != nil {
		m.log.Warn("load channels", "err", err)
		return
	}
	channels := map[int64]store.Channel{}
	for _, ch := range list {
		channels[ch.ID] = ch
	}
	m.sendReport(ctx, now)
	m.summarizeHeld(ctx, channels, now)
	m.retryDeliveries(ctx, channels, now)
	m.remind(ctx, list, now)
}

func (m *Monitor) retryDeliveries(ctx context.Context, channels map[int64]store.Channel, now time.Time) {
	due, err := m.st.DueDeliveries(ctx, now)
	if err != nil {
		m.log.Warn("load deliveries", "err", err)
		return
	}
	for _, d := range due {
		ch, ok := channels[d.ChannelID]
		if ok && ch.Enabled && !d.Critical && channelConfig(ch).QuietAt(now) {
			continue // wait for the morning
		}
		var p storedMessage
		switch {
		case !ok || !ch.Enabled:
			d.Status, d.Error = "failed", "The channel is turned off or removed."
		case json.Unmarshal([]byte(d.Payload), &p) != nil:
			d.Status, d.Error = "failed", "The stored message can't be read."
		default:
			p.Message.Repeat = p.Repeat
			sendCtx, cancel := context.WithTimeout(ctx, time.Minute)
			err := m.send(sendCtx, ch, p.Message)
			cancel()
			m.countAlert(ch.Kind, err == nil)
			d.Attempts++
			switch {
			case err == nil:
				d.Status, d.Error = "sent", ""
			case d.Attempts > len(retryDelays):
				d.Status, d.Error = "failed", redact(ch, err)
				m.log.Warn("notification given up", "channel", ch.Name, "err", d.Error)
			default:
				d.Status, d.Error, d.Next = "retry", redact(ch, err), now.Add(retryDelays[max(d.Attempts, 1)-1])
			}
		}
		if d.Status != "retry" {
			d.Next, d.Payload = time.Time{}, ""
		}
		d.Updated = now
		if err := m.st.UpdateDelivery(ctx, d); err != nil {
			m.log.Warn("record delivery", "err", err)
		}
	}
}

// downChecks are the checks with an open incident of their own that report to a channel.
func (m *Monitor) downChecks(channelID int64) (out []downCheck) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.states {
		if s.incident == 0 || s.status != StatusDown || s.root != "" || s.chk == nil || !s.chk.Enabled || !slices.Contains(s.chk.Channels, channelID) {
			continue
		}
		d := downCheck{check: *s.chk, incident: s.incident, since: s.downAt}
		if s.last != nil {
			d.cause = s.last.Msg
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b downCheck) int { return strings.Compare(a.check.Name, b.check.Name) })
	return out
}

type downCheck struct {
	check    store.Check
	incident int64
	since    time.Time
	cause    string
}

func (m *Monitor) summarizeHeld(ctx context.Context, channels map[int64]store.Channel, now time.Time) {
	held, err := m.st.HeldDeliveries(ctx)
	if err != nil {
		m.log.Warn("load held alerts", "err", err)
		return
	}
	byChannel := map[int64][]store.Delivery{}
	for _, d := range held {
		byChannel[d.ChannelID] = append(byChannel[d.ChannelID], d)
	}
	for id, list := range byChannel {
		ch, ok := channels[id]
		if ok && ch.Enabled && channelConfig(ch).QuietAt(now) {
			continue
		}
		if !ok || !ch.Enabled {
			for _, d := range list {
				d.Status, d.Error, d.Payload, d.Updated = "failed", "The channel is turned off or removed.", "", now
				m.st.UpdateDelivery(ctx, d) //nolint:errcheck // tried again next pass
			}
			continue
		}
		var lines []string
		var ids []int64
		for _, d := range list {
			ids = append(ids, d.ID)
			lines = append(lines, d.Created.Local().Format("15:04")+"  "+d.Title)
		}
		if len(lines) > 20 {
			lines = append(lines[:20], fmt.Sprintf("…and %d more.", len(list)-20))
		}
		status, text := "up", "Held during quiet hours:\n"+strings.Join(lines, "\n")
		var names []string
		for _, d := range m.downChecks(id) {
			names = append(names, d.check.Name)
		}
		if len(names) > 0 {
			status = "down"
			text += "\n\nStill down: " + strings.Join(names, ", ") + "."
		} else {
			text += "\n\nNothing is down now."
		}
		title := fmt.Sprintf("While it was quiet: %d alerts", len(list))
		if len(list) == 1 {
			title = "While it was quiet: 1 alert"
		}
		msg := notify.Message{Status: status, Event: notify.EventChecks, Title: title, Text: text, URL: m.getPublicURL(), Repeat: true}
		if err := m.st.SummarizeHeld(ctx, ids, store.Delivery{ChannelID: id, Created: now, Updated: now, Next: now, Status: "retry", Title: title, Payload: encodeMessage(msg)}); err != nil {
			m.log.Warn("quiet hours summary", "err", err)
		}
	}
}

// remind repeats a lasting outage every RemindHours of each channel.
func (m *Monitor) remind(ctx context.Context, channels []store.Channel, now time.Time) {
	for _, ch := range channels {
		cfg := channelConfig(ch)
		if !ch.Enabled || cfg.RemindHours <= 0 || !cfg.WantsEvent(notify.EventChecks) {
			continue
		}
		for _, d := range m.downChecks(ch.ID) {
			critical := ParseSettings(d.check.Settings).Critical
			if m.quiet(d.check, now) || (!critical && cfg.QuietAt(now)) {
				continue
			}
			key := fmt.Sprintf("remind:%d", d.incident)
			last, err := m.st.LastKeyed(ctx, ch.ID, key)
			if err != nil {
				continue
			}
			if last.IsZero() {
				last = d.since
			}
			if now.Sub(last) < time.Duration(cfg.RemindHours)*time.Hour {
				continue
			}
			down := now.Sub(d.since)
			msg := notify.Message{Status: "down", Event: notify.EventChecks, Repeat: true,
				Title: "Still down: " + d.check.Name,
				Text:  fmt.Sprintf("Down for %s. %s", notify.HumanDuration(down), d.cause),
				Cause: d.cause, Since: d.since, Stack: stackOf(d.check), HostID: d.check.HostID, URL: m.getPublicURL(),
				Data: []map[string]any{{"checkId": d.check.ID, "check": d.check.Name, "status": "down", "cause": d.cause, "at": now.UTC().Format(time.RFC3339)}}}
			sendCtx, cancel := context.WithTimeout(ctx, time.Minute)
			if err := m.deliverOne(sendCtx, ch, msg, sendOpts{critical: critical, key: key}, now); err != nil {
				m.log.Warn("reminder failed", "channel", ch.Name, "err", redact(ch, err))
			}
			cancel()
		}
	}
}
