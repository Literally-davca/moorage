package monitor

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Cron is a parsed 5-field expression (minute hour day month weekday) for push checks.
type Cron struct {
	min, hour, dom, month, dow uint64
	domAny, dowAny             bool
}

var errCron = errors.New("Use five cron fields: minute hour day month weekday, for example 0 3 * * *.")

// ParseCron accepts numbers, *, lists, ranges and steps. Weekday 0 and 7 are Sunday.
func ParseCron(expr string) (Cron, error) {
	f := strings.Fields(expr)
	if len(f) != 5 {
		return Cron{}, errCron
	}
	var c Cron
	var err error
	for i, p := range []struct {
		dst    *uint64
		lo, hi int
	}{{&c.min, 0, 59}, {&c.hour, 0, 23}, {&c.dom, 1, 31}, {&c.month, 1, 12}, {&c.dow, 0, 7}} {
		if *p.dst, err = cronField(f[i], p.lo, p.hi); err != nil {
			return Cron{}, err
		}
	}
	if c.dow&(1<<7) != 0 {
		c.dow |= 1
	}
	c.domAny, c.dowAny = strings.HasPrefix(f[2], "*"), strings.HasPrefix(f[4], "*")
	if c.Next(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)).IsZero() {
		return Cron{}, errors.New("That cron expression never happens.")
	}
	return c, nil
}

func cronField(s string, lo, hi int) (uint64, error) {
	var set uint64
	for _, part := range strings.Split(s, ",") {
		rng, stepStr, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n < 1 {
				return 0, errCron
			}
			step = n
		}
		from, to := lo, hi
		if rng != "*" {
			a, b, isRange := strings.Cut(rng, "-")
			n, err := strconv.Atoi(a)
			if err != nil {
				return 0, errCron
			}
			from, to = n, n
			if isRange {
				if to, err = strconv.Atoi(b); err != nil {
					return 0, errCron
				}
			} else if hasStep {
				to = hi
			}
		}
		if from < lo || to > hi || from > to {
			return 0, errCron
		}
		for v := from; v <= to; v += step {
			set |= 1 << v
		}
	}
	return set, nil
}

func (c Cron) dayMatches(t time.Time) bool {
	dom, dow := c.dom&(1<<t.Day()) != 0, c.dow&(1<<int(t.Weekday())) != 0
	// Classic cron: with both day fields restricted, either one is enough.
	if !c.domAny && !c.dowAny {
		return dom || dow
	}
	return dom && dow
}

// Next is the first matching minute after t in t's time zone (zero when there is none within
// five years). A wall-clock time repeated by the end of summer time counts once.
func (c Cron) Next(t time.Time) time.Time {
	loc := t.Location()
	prevWall := t.Format("2006-01-02 15:04")
	n := t.Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(5, 0, 0)
	for n.Before(limit) {
		switch {
		case c.month&(1<<int(n.Month())) == 0:
			n = time.Date(n.Year(), n.Month()+1, 1, 0, 0, 0, 0, loc)
		case !c.dayMatches(n):
			n = time.Date(n.Year(), n.Month(), n.Day()+1, 0, 0, 0, 0, loc)
		case c.hour&(1<<n.Hour()) == 0 || c.min&(1<<n.Minute()) == 0 || n.Format("2006-01-02 15:04") <= prevWall:
			n = n.Add(time.Minute)
		default:
			return n
		}
	}
	return time.Time{}
}
