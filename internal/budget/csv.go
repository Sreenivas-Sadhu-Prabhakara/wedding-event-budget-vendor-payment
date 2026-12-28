package budget

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

// WriteCalendarCSV writes the payment calendar as a spreadsheet: one row per
// open amount, overdue first, then due soon, later, and those with no date.
// Amounts are written as plain decimals with the currency in its own column,
// so a spreadsheet sums them without parsing symbols.
func WriteCalendarCSV(w io.Writer, cal Calendar) error {
	out := csv.NewWriter(w)
	_ = out.Write([]string{"status", "due", "days_late", "event", "event_closed", "category", "vendor", "instalment", "currency", "open_amount", "contracted"})
	groups := []struct {
		name  string
		items []CalendarItem
	}{{"overdue", cal.Overdue}, {"due by " + cal.Until.String(), cal.DueSoon}, {"later", cal.Later}, {"no due date", cal.NoDate}, {"no amount entered", cal.NoAmount}}
	for _, g := range groups {
		for _, it := range g.items {
			days := ""
			if it.DaysLate > 0 {
				days = strconv.Itoa(it.DaysLate)
			}
			_ = out.Write([]string{g.name, it.Due.String(), days, cell(it.EventName), yesNo(it.Closed), cell(it.Category), cell(it.Vendor),
				cell(it.Label), string(it.Open.Currency), decimal(it.Open.Minor), yesNo(it.Contract)})
		}
	}
	out.Flush()
	return out.Error()
}

func decimal(minor int64) string {
	s := Format(INR, minor) // ₹ and Indian commas, stripped below
	return strings.NewReplacer("₹", "", ",", "").Replace(s)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// cell stops a typed name that starts with =, +, - or @ from running as a
// formula when the file is opened in a spreadsheet.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
