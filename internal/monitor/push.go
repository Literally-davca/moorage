package monitor

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"moorage/internal/store"
)

// KindPush is a dead man's switch: the job calls Moorage, and silence is the failure.
const KindPush = "push"

const (
	MaxPushInterval = 31 * 86400
	maxPushMsg      = 256
	maxPushBody     = 4096
	pushPerMinute   = 12
	pushEarly       = 30 * time.Second // a job finishing just before its cron minute still counts for it
)

// ErrPingRate means a check is being pinged far too often.
var ErrPingRate = errors.New("too many pings")

// Ping is one call of a push URL.
type Ping struct {
	Start  bool // the job started; nothing is reported yet
	Down   bool
	Msg    string
	Body   string
	PingMS int
}

type pushRuntime struct {
	locks sync.Map // check id -> *sync.Mutex: results of one check are handled one at a time
	mu    sync.Mutex
	hits  map[int64][]time.Time
}

func (p *pushRuntime) lock(id int64) func() {
	v, _ := p.locks.LoadOrStore(id, &sync.Mutex{})
	l := v.(*sync.Mutex)
	l.Lock()
	return l.Unlock
}

func (p *pushRuntime) allow(id int64, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.hits == nil {
		p.hits = map[int64][]time.Time{}
	}
	keep := p.hits[id][:0]
	for _, t := range p.hits[id] {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	if len(keep) >= pushPerMinute {
		p.hits[id] = keep
		return false
	}
	p.hits[id] = append(keep, now)
	return true
}

// cleanText keeps the tail of what a job sent, as valid UTF-8 without control bytes.
func cleanText(s string, limit int) string {
	if len(s) > limit {
		s = s[len(s)-limit:]
		for len(s) > 0 && !utf8.RuneStart(s[0]) {
			s = s[1:]
		}
	}
	s = strings.ToValidUTF8(s, "?")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s))
}

// Ping records a call of an enabled push check.
func (m *Monitor) Ping(ctx context.Context, c store.Check, p Ping, now time.Time) error {
	if !m.push.allow(c.ID, now) {
		return ErrPingRate
	}
	defer m.push.lock(c.ID)()
	if p.Start {
		if err := m.st.SetPushStart(ctx, c.ID, now); err != nil {
			return err
		}
		m.rearm(c.ID)
		return nil
	}
	prev, err := m.st.PushState(ctx, c.ID)
	if err != nil {
		return err
	}
	body := cleanText(p.Body, maxPushBody)
	if err := m.st.SetPushBeat(ctx, c.ID, now, body); err != nil {
		return err
	}
	msg := cleanText(p.Msg, maxPushMsg)
	out := Outcome{OK: !p.Down, Msg: msg, Latency: time.Duration(p.PingMS) * time.Millisecond}
	if prev.Started.After(prev.Last) {
		out.Latency = now.Sub(prev.Started)
	}
	if msg == "" {
		out.Msg = "Heartbeat received."
		if p.Down {
			out.Msg = "The job reported a failure."
		}
	}
	if p.Down {
		out.Body = body
	}
	m.handle(c, out, now)
	m.rearm(c.ID)
	return nil
}

// rearm makes the runner of a push check compute its deadline again.
func (m *Monitor) rearm(id int64) {
	m.mu.Lock()
	kick := m.kicks[id]
	m.mu.Unlock()
	select {
	case kick <- struct{}{}:
	default:
	}
}

// pushDue is when a push check counts as missed and why; zero while it waits for the first
// ping. missed is when the last miss was recorded, boot when this hub started watching.
func pushDue(c store.Check, p store.PushState, missed, boot time.Time) (time.Time, string) {
	st := ParseSettings(c.Settings)
	interval := time.Duration(c.Interval) * time.Second
	grace := time.Duration(st.Grace) * time.Second
	loc := time.Local
	next := func(from time.Time) time.Time { return from.Add(interval) }
	if st.Cron != "" {
		if l, err := time.LoadLocation(st.TZ); err == nil && st.TZ != "" {
			loc = l
		}
		if cr, err := ParseCron(st.Cron); err == nil {
			next = func(from time.Time) time.Time { return cr.Next(from.In(loc).Add(pushEarly)) }
		}
	}
	var due time.Time
	var msg string
	if !p.Last.IsZero() {
		due = next(p.Last).Add(grace)
		msg = "No heartbeat since " + p.Last.In(loc).Format("2006-01-02 15:04") + "."
	}
	if limit := time.Duration(st.MaxRuntime) * time.Second; limit > 0 && p.Started.After(p.Last) {
		if end := p.Started.Add(limit); due.IsZero() || end.Before(due) {
			due = end
			msg = "The job started at " + p.Started.In(loc).Format("15:04") + " and did not finish within " + human(limit) + "."
		}
	}
	if due.IsZero() {
		return due, ""
	}
	// Moorage's own restart must not look like a missed job.
	bootGrace := grace
	if bootGrace == 0 {
		bootGrace = time.Minute
	}
	if earliest := boot.Add(min(bootGrace, interval)); due.Before(earliest) {
		due = earliest
	}
	if !missed.IsZero() && !missed.Before(due) {
		due = next(missed) // already recorded: once more per period while it stays silent
	}
	return due, msg
}

// runPush watches the deadline of a push check; a kick means the deadline may have moved.
func (m *Monitor) runPush(ctx context.Context, c store.Check, kick <-chan struct{}) {
	var missed, retry time.Time
	for {
		p, err := m.st.PushState(ctx, c.ID)
		if err != nil && ctx.Err() == nil {
			m.log.Error("push state", "check", c.ID, "err", err)
		}
		due, msg := pushDue(c, p, missed, m.started)
		wait := time.Hour
		if !due.IsZero() {
			if due.Before(retry) {
				due = retry
			}
			wait = max(time.Until(due), 0)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-kick:
			t.Stop()
			retry = time.Time{}
			continue
		case <-t.C:
		}
		if due.IsZero() {
			continue
		}
		unlock := m.push.lock(c.ID)
		// A ping may have arrived while the timer fired.
		if now := time.Now(); ctx.Err() == nil {
			if fresh, err := m.st.PushState(ctx, c.ID); err == nil && fresh.Last.Equal(p.Last) && fresh.Started.Equal(p.Started) {
				m.handle(c, Outcome{Msg: msg}, now)
				switch m.State(c.ID).Status {
				case StatusDown:
					missed, retry = now, time.Time{}
				default: // silenced or in maintenance: look again shortly
					retry = now.Add(time.Minute)
				}
			}
		}
		unlock()
	}
}
