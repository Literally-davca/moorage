package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"moorage/internal/notify"
)

// Monthly availability and outage report.

// Report covers one calendar month in the hub's time zone.
type Report struct {
	Month  string        `json:"month"` // 2026-05
	From   time.Time     `json:"from"`
	To     time.Time     `json:"to"` // now, while the month is running
	Checks []ReportCheck `json:"checks"`
}

// ReportCheck is one check's month. Uptime is nil without results: no data is not 100 %.
type ReportCheck struct {
	Name        string           `json:"name"`
	Kind        string           `json:"kind"`
	CoveredFrom *time.Time       `json:"coveredFrom,omitempty"`
	Uptime      *float64         `json:"uptime"`
	DownSeconds int64            `json:"downSeconds"`
	Incidents   []ReportIncident `json:"incidents"`
}

// ReportIncident is the part of an outage that falls into the month.
type ReportIncident struct {
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Ongoing bool      `json:"ongoing,omitempty"`
	Cause   string    `json:"cause"`
}

// BuildReport collects the month "2006-01".
func (m *Monitor) BuildReport(ctx context.Context, month string, now time.Time) (Report, error) {
	from, err := time.ParseInLocation("2006-01", month, time.Local)
	if err != nil {
		return Report{}, errors.New("Use a month such as 2026-05.")
	}
	if from.After(now) {
		return Report{}, errors.New("That month has not started yet.")
	}
	to := from.AddDate(0, 1, 0)
	if now.Before(to) {
		to = now
	}
	r := Report{Month: month, From: from, To: to, Checks: []ReportCheck{}}
	checks, err := m.st.Checks(ctx)
	if err != nil {
		return r, err
	}
	for _, c := range checks {
		up, total, first, err := m.st.UptimeIn(ctx, c.ID, from, to)
		if err != nil {
			return r, err
		}
		incidents, err := m.st.IncidentsBetween(ctx, c.ID, from, to)
		if err != nil {
			return r, err
		}
		if total == 0 && len(incidents) == 0 {
			if !c.Enabled {
				continue
			}
		}
		rc := ReportCheck{Name: c.Name, Kind: c.Kind, Incidents: []ReportIncident{}}
		if total > 0 {
			pct := float64(up) * 100 / float64(total)
			rc.Uptime, rc.CoveredFrom = &pct, &first
		}
		for _, in := range incidents {
			ri := ReportIncident{Start: in.StartedAt, End: in.EndedAt, Cause: in.Cause}
			if ri.Start.Before(from) {
				ri.Start = from
			}
			if ri.End.IsZero() || ri.End.After(to) {
				ri.Ongoing, ri.End = in.EndedAt.IsZero(), to
			}
			rc.DownSeconds += int64(ri.End.Sub(ri.Start).Seconds())
			rc.Incidents = append(rc.Incidents, ri)
		}
		r.Checks = append(r.Checks, rc)
	}
	return r, nil
}

func percent(p *float64) string {
	if p == nil {
		return "no data"
	}
	// never round an outage up to 100 %
	if *p < 100 && *p > 99.99 {
		return "99.99 %"
	}
	return fmt.Sprintf("%.2f %%", *p)
}

func cell(s string) string { return strings.NewReplacer("|", "\\|", "\n", " ", "\r", "").Replace(s) }

// Markdown renders the report for download.
func (r Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Availability report %s\n\nPeriod: %s to %s (%s)\n\n| Check | Uptime | Outages | Time down | Data from |\n|---|---|---|---|---|\n",
		r.Month, r.From.Format("2006-01-02"), r.To.Format("2006-01-02 15:04"), r.From.Format("MST"))
	for _, c := range r.Checks {
		since := "-"
		if c.CoveredFrom != nil {
			since = c.CoveredFrom.Local().Format("2006-01-02")
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %s | %s |\n", cell(c.Name), percent(c.Uptime), len(c.Incidents), notify.HumanDuration(time.Duration(c.DownSeconds)*time.Second), since)
	}
	b.WriteString("\n## Outages\n")
	none := true
	for _, c := range r.Checks {
		for _, in := range c.Incidents {
			none = false
			end := in.End.Local().Format("2006-01-02 15:04")
			if in.Ongoing {
				end = "ongoing"
			}
			fmt.Fprintf(&b, "\n- **%s**: %s to %s. %s", cell(c.Name), in.Start.Local().Format("2006-01-02 15:04"), end, cell(in.Cause))
		}
	}
	if none {
		b.WriteString("\nNone.")
	}
	b.WriteString("\n")
	return b.String()
}

// ReportSchedule is the optional monthly summary.
type ReportSchedule struct {
	ChannelID int64  `json:"channelId"` // 0 = off
	LastSent  string `json:"lastSent,omitempty"`
}

const reportSetting = "sla_report"

// ReportSchedule reads the monthly summary setting.
func (m *Monitor) ReportSchedule(ctx context.Context) (s ReportSchedule, err error) {
	raw, err := m.st.GetSetting(ctx, reportSetting)
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &s)
	}
	return s, err
}

// SetReportChannel turns the monthly summary on or off. The first one goes out on the 1st
// of the next month.
func (m *Monitor) SetReportChannel(ctx context.Context, channelID int64, now time.Time) error {
	s, err := m.ReportSchedule(ctx)
	if err != nil {
		return err
	}
	if s.ChannelID == 0 {
		s.LastSent = previousMonth(now)
	}
	s.ChannelID = channelID
	return m.saveReportSchedule(ctx, s)
}

func (m *Monitor) saveReportSchedule(ctx context.Context, s ReportSchedule) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return m.st.SetSetting(ctx, reportSetting, string(b))
}

func previousMonth(now time.Time) string {
	now = now.Local()
	return time.Date(now.Year(), now.Month()-1, 1, 12, 0, 0, 0, time.Local).Format("2006-01")
}

// sendReport mails last month once, also when the hub was off on the 1st.
func (m *Monitor) sendReport(ctx context.Context, now time.Time) {
	s, err := m.ReportSchedule(ctx)
	if err != nil || s.ChannelID == 0 || s.LastSent >= previousMonth(now) {
		return
	}
	ch, err := m.st.ChannelByID(ctx, s.ChannelID)
	if err != nil || !ch.Enabled {
		return
	}
	r, err := m.BuildReport(ctx, previousMonth(now), now)
	if err != nil {
		m.log.Warn("monthly report", "err", err)
		return
	}
	s.LastSent = r.Month
	if err := m.saveReportSchedule(ctx, s); err != nil {
		return // better late than twice
	}
	// worst first, short enough for chat services
	slices.SortStableFunc(r.Checks, func(a, b ReportCheck) int { return int(b.DownSeconds - a.DownSeconds) })
	var lines []string
	for i, c := range r.Checks {
		if i == 20 {
			lines = append(lines, fmt.Sprintf("…and %d more.", len(r.Checks)-i))
			break
		}
		lines = append(lines, fmt.Sprintf("%s: %s, %d outages", c.Name, percent(c.Uptime), len(c.Incidents)))
	}
	msg := notify.Message{Status: "up", Title: "Availability report " + r.Month, Text: strings.Join(lines, "\n"), URL: m.getPublicURL()}
	sendCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := m.deliverOne(sendCtx, ch, msg, sendOpts{}, now); err != nil {
		m.log.Warn("monthly report failed", "channel", ch.Name, "err", redact(ch, err))
	}
}
