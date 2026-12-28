package budget

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Date is a calendar day with no time and no zone: a due date on a vendor
// contract, the day a payment was made. Comparing time.Time values parsed in
// different zones is the classic way to be a day out on a due date, so the
// type carries only the day.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// ISO is the only format read or written, which is what <input type="date"> sends.
const ISO = "2006-01-02"

// NewDate normalises as it builds (2026-13-01 is January 2027).
func NewDate(year int, month time.Month, day int) Date {
	return fromTime(time.Date(year, month, day, 0, 0, 0, 0, time.UTC))
}

func fromTime(t time.Time) Date { return Date{t.Year(), t.Month(), t.Day()} }

func (d Date) time() time.Time { return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC) }

// Zero reports a date that was never set.
func (d Date) Zero() bool { return d == Date{} }

func (d Date) String() string {
	if d.Zero() {
		return ""
	}
	return d.time().Format(ISO)
}

// Before and After compare calendar days.
func (d Date) Before(o Date) bool { return d.time().Before(o.time()) }
func (d Date) After(o Date) bool  { return d.time().After(o.time()) }

// ParseDate reads YYYY-MM-DD and refuses a day not in its month (2027-02-29).
// An empty string is the zero date.
func ParseDate(raw string) (Date, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Date{}, nil
	}
	t, err := time.ParseInLocation(ISO, raw, time.UTC)
	if err != nil || t.Format(ISO) != raw {
		return Date{}, fmt.Errorf("%q is not a real date in YYYY-MM-DD form", raw)
	}
	if t.Year() < 2000 || t.Year() > 2200 {
		return Date{}, fmt.Errorf("%q is outside the years this tool plans for", raw)
	}
	return fromTime(t), nil
}

// MustDate is for tests, where a bad literal is a bug.
func MustDate(raw string) Date {
	d, err := ParseDate(raw)
	if err != nil {
		panic(err)
	}
	return d
}

func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

func (d *Date) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return fmt.Errorf("could not read a date from %s", string(raw))
	}
	parsed, err := ParseDate(s)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// Today is the day on this machine's own clock, read at the moment it is
// asked for, never cached: a page left open overnight must not keep
// yesterday's date.
func Today() Date { return fromTime(time.Now()) }

// DaysBetween counts whole days from a to b, negative when b is earlier.
func DaysBetween(a, b Date) int { return int(b.time().Sub(a.time()).Hours() / 24) }

// AddDays moves a date by whole days.
func AddDays(d Date, days int) Date { return fromTime(d.time().AddDate(0, 0, days)) }
