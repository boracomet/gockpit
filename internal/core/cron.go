package core

import (
	"strconv"
	"strings"
	"time"
)

// Schedule is a cron expression of five fields, ready to be compared with a time.
type Schedule struct {
	min, hour, day, month, week uint64
	anyDay, anyWeek             bool
}

var cronNames = strings.NewReplacer("sun", "0", "mon", "1", "tue", "2", "wed", "3", "thu", "4", "fri", "5", "sat", "6",
	"jan", "1", "feb", "2", "mar", "3", "apr", "4", "may", "5", "jun", "6", "jul", "7", "aug", "8", "sep", "9", "oct", "10", "nov", "11", "dec", "12")

func ParseCron(s string) (c Schedule, err error) {
	bad := Bad("when", T("This is not a time cron understands. Example: 0 3 * * * runs every night at 3.", "Bu, cron'un anladığı bir zaman değil. Örnek: 0 3 * * * her gece 3'te çalışır."))
	switch strings.TrimSpace(s) {
	case "@hourly":
		s = "0 * * * *"
	case "@daily", "@midnight":
		s = "0 0 * * *"
	case "@weekly":
		s = "0 0 * * 0"
	case "@monthly":
		s = "0 0 1 * *"
	}
	f := strings.Fields(strings.ToLower(s))
	if len(f) != 5 {
		return c, bad
	}
	f[3], f[4] = cronNames.Replace(f[3]), cronNames.Replace(f[4])
	c.anyDay, c.anyWeek = strings.HasPrefix(f[2], "*"), strings.HasPrefix(f[4], "*")
	for i, p := range []struct {
		to        *uint64
		low, high int
	}{{&c.min, 0, 59}, {&c.hour, 0, 23}, {&c.day, 1, 31}, {&c.month, 1, 12}, {&c.week, 0, 7}} {
		bits, ok := cronField(f[i], p.low, p.high)
		if !ok {
			return c, bad
		}
		*p.to = bits
	}
	if c.week&(1<<7) != 0 {
		c.week |= 1 // 7 is Sunday too
	}
	return c, nil
}

func cronField(s string, low, high int) (bits uint64, ok bool) {
	for part := range strings.SplitSeq(s, ",") {
		span, step, stepped := strings.Cut(part, "/")
		by := 1
		if stepped {
			n, err := strconv.Atoi(step)
			if err != nil || n < 1 || n > high {
				return 0, false
			}
			by = n
		}
		from, to := low, high
		if span != "*" {
			a, b, ranged := strings.Cut(span, "-")
			n, err := strconv.Atoi(a)
			if err != nil {
				return 0, false
			}
			from = n
			if ranged {
				if to, err = strconv.Atoi(b); err != nil {
					return 0, false
				}
			} else if !stepped {
				to = n
			}
		}
		if from < low || to > high || from > to {
			return 0, false
		}
		for i := from; i <= to; i += by {
			bits |= 1 << i
		}
	}
	return bits, bits != 0
}

// Due tells whether a job runs in the minute of t. As in cron, day and weekday count as "or" when both are given.
func (c Schedule) Due(t time.Time) bool {
	on := func(bits uint64, n int) bool { return bits&(1<<n) != 0 }
	if !on(c.min, t.Minute()) || !on(c.hour, t.Hour()) || !on(c.month, int(t.Month())) {
		return false
	}
	day, week := on(c.day, t.Day()), on(c.week, int(t.Weekday()))
	if c.anyDay || c.anyWeek {
		return day && week
	}
	return day || week
}

// Next is the first minute after t in which a job runs, or the zero time when there is none within a year.
func (c Schedule) Next(t time.Time) time.Time {
	t = t.Truncate(time.Minute).Add(time.Minute)
	for end := t.AddDate(1, 0, 1); t.Before(end); {
		if c.month&(1<<int(t.Month())) == 0 {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if c.Due(t) {
			return t
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}
}
