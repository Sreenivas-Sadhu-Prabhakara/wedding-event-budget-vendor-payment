package budget

import (
	"fmt"
	"sort"
	"strings"
)

// State of a dated (or undated) amount owed to a vendor.
const (
	StatePaid     = "paid"
	StateOverdue  = "overdue"
	StateDueSoon  = "due-soon" // due today or inside the horizon
	StateLater    = "later"    // due after the horizon
	StateNoDate   = "no-date"  // owed, but no due date has been set for it
	StateNoAmount = "no-amount"
)

// Slot is one amount a line owes: an instalment, or the part of the cost
// basis no instalment covers.
type Slot struct {
	Label    string `json:"label"`
	Due      Date   `json:"due"`
	Amount   Money  `json:"amount"`
	Settled  Money  `json:"settled"`
	Open     Money  `json:"open"`
	State    string `json:"state"`
	DaysLate int    `json:"daysLate"`
}

// LineView is a line with everything replayed from the log.
type LineView struct {
	Line
	Basis       Money    `json:"basis"`
	ClientPrice Money    `json:"clientPrice"`
	Paid        Money    `json:"paid"`     // cash out to the vendor
	Withheld    Money    `json:"withheld"` // tax withheld from the vendor's payments
	Settled     Money    `json:"settled"`  // paid + withheld
	Outstanding Money    `json:"outstanding"`
	Overpaid    Money    `json:"overpaid"`
	Cost        Money    `json:"cost"` // what the line is expected to cost: basis, or settled if more
	Margin      Money    `json:"margin"`
	Slots       []Slot   `json:"slots"`
	Flags       []string `json:"flags"`
}

// Horizon bounds for the "due soon" window, in days.
const (
	DefaultHorizon = 14
	MaxHorizon     = 366
)

func (b *Book) lineView(l Line, c Currency, asOf Date, horizon int) LineView {
	m := func(v int64) Money { return Money{v, c} }
	var paid, withheld int64
	for _, e := range b.live() {
		if e.Kind == VendorPayment && e.LineID == l.ID && !e.Date.After(asOf) {
			paid += e.AmountMinor
			withheld += e.WithheldMinor
		}
	}
	settled := paid + withheld
	basis := l.CostBasis()
	cost := max(basis, settled)
	v := LineView{Line: l, Basis: m(basis), ClientPrice: m(l.ClientPriceMinor), Paid: m(paid), Withheld: m(withheld),
		Settled: m(settled), Outstanding: m(max(basis-settled, 0)), Overpaid: m(max(settled-basis, 0)),
		Cost: m(cost), Margin: m(l.ClientPriceMinor - cost), Slots: []Slot{}, Flags: []string{}}

	if l.NoCost {
		return v
	}
	// Payments settle the dated instalments in due-date order, earliest
	// first, and only then the part with no date.
	order := make([]Installment, len(l.Installments))
	copy(order, l.Installments)
	sort.SliceStable(order, func(i, j int) bool { return order[i].Due.Before(order[j].Due) })
	left := settled
	until := AddDays(asOf, horizon)
	var scheduled int64
	for _, inst := range order {
		scheduled += inst.AmountMinor
		take := min(left, inst.AmountMinor)
		left -= take
		s := Slot{Label: inst.Label, Due: inst.Due, Amount: m(inst.AmountMinor), Settled: m(take), Open: m(inst.AmountMinor - take)}
		switch {
		case s.Open.Minor == 0:
			s.State = StatePaid
		case inst.Due.Before(asOf):
			s.State, s.DaysLate = StateOverdue, DaysBetween(inst.Due, asOf)
		case !inst.Due.After(until):
			s.State = StateDueSoon
		default:
			s.State = StateLater
		}
		v.Slots = append(v.Slots, s)
	}
	if rest := basis - scheduled; rest > 0 {
		take := min(left, rest)
		s := Slot{Label: "No due date set", Amount: m(rest), Settled: m(take), Open: m(rest - take), State: StateNoDate}
		if s.Open.Minor == 0 {
			s.State = StatePaid
		}
		v.Slots = append(v.Slots, s)
	}

	if !l.Contracted {
		v.Flags = append(v.Flags, "estimate only — no contract yet, so the cost can still move")
		if l.EstimateMinor == 0 {
			v.Flags = append(v.Flags, "no cost entered at all: this line counts as nought in the margin")
			v.Slots = append(v.Slots, Slot{Label: "No amount entered", Amount: m(0), Settled: m(0), Open: m(0), State: StateNoAmount})
		}
	}
	if v.Overpaid.Minor > 0 {
		v.Flags = append(v.Flags, fmt.Sprintf("paid %s more than the %s: the margin counts what was actually paid", Format(c, v.Overpaid.Minor), basisWord(l)))
	}
	if withheld > 0 {
		v.Flags = append(v.Flags, fmt.Sprintf("%s tax withheld from this vendor counts as settled, and is yours to deposit with the tax office", Format(c, withheld)))
	}
	return v
}

// EventView is one event's budget, billing, margin and cash, replayed.
type EventView struct {
	Event
	AsOf     Date       `json:"asOf"`
	Horizon  int        `json:"horizon"`
	Lines    []LineView `json:"lines"`
	TaxLabel string     `json:"taxLabel"`

	Billable    Money  `json:"billable"` // sum of client prices
	Cost        Money  `json:"cost"`     // sum of expected costs
	Margin      Money  `json:"margin"`
	MarginPct   string `json:"marginPct"` // "" when nothing has a client price
	Provisional bool   `json:"provisional"`

	VendorPaid     Money `json:"vendorPaid"`
	VendorWithheld Money `json:"vendorWithheld"`
	VendorSettled  Money `json:"vendorSettled"`
	VendorOpen     Money `json:"vendorOpen"`
	Overdue        Money `json:"overdue"`
	DueSoon        Money `json:"dueSoon"`
	Later          Money `json:"later"`
	NoDate         Money `json:"noDate"`

	Billed         Money `json:"billed"`
	Received       Money `json:"received"`       // cash in from the client
	ClientWithheld Money `json:"clientWithheld"` // tax the client deducted
	ClientOwes     Money `json:"clientOwes"`     // billed − received − withheld
	Unbilled       Money `json:"unbilled"`       // billable − billed

	Cash             Money `json:"cash"`             // received − paid out − tax withheld still to deposit
	CashAfterDue     Money `json:"cashAfterDue"`     // cash − overdue − due soon
	SpendAheadOfBill Money `json:"spendAheadOfBill"` // settled with vendors beyond what was billed

	Warnings   []string   `json:"warnings"`
	LookAlikes [][]string `json:"lookAlikes"`
}

// EventView replays one event as of a day, with a due-soon horizon in days.
func (b *Book) EventView(id string, asOf Date, horizon int) (EventView, error) {
	ev, ok := b.Event(id)
	if !ok {
		return EventView{}, fmt.Errorf("no event %q", id)
	}
	if horizon < 0 || horizon > MaxHorizon {
		return EventView{}, fmt.Errorf("the window must be 0 to %d days", MaxHorizon)
	}
	c := ev.Currency
	m := func(v int64) Money { return Money{v, c} }
	out := EventView{Event: ev, AsOf: asOf, Horizon: horizon, Lines: []LineView{}, TaxLabel: ev.TaxBasis.Label(),
		Warnings: []string{}, LookAlikes: [][]string{}}

	var billable, cost, paid, withheld, settled, open, overdue, soon, later, nodate int64
	estimates, unpriced := 0, 0
	for _, l := range b.LinesOf(id) {
		v := b.lineView(l, c, asOf, horizon)
		out.Lines = append(out.Lines, v)
		billable += l.ClientPriceMinor
		cost += v.Cost.Minor
		paid += v.Paid.Minor
		withheld += v.Withheld.Minor
		settled += v.Settled.Minor
		open += v.Outstanding.Minor
		if !l.NoCost && !l.Contracted {
			estimates++
			if l.EstimateMinor == 0 {
				unpriced++
			}
		}
		for _, s := range v.Slots {
			switch s.State {
			case StateOverdue:
				overdue += s.Open.Minor
			case StateDueSoon:
				soon += s.Open.Minor
			case StateLater:
				later += s.Open.Minor
			case StateNoDate:
				nodate += s.Open.Minor
			}
		}
	}

	var billed, received, cwithheld int64
	for _, e := range b.live() {
		if e.EventID != id || e.Date.After(asOf) {
			continue
		}
		switch e.Kind {
		case ClientInvoice:
			billed += e.AmountMinor
		case ClientReceipt:
			received += e.AmountMinor
			cwithheld += e.WithheldMinor
		}
	}

	out.Billable, out.Cost, out.Margin = m(billable), m(cost), m(billable-cost)
	out.MarginPct, _ = Percent(billable-cost, billable)
	out.Provisional = estimates > 0 || billable == 0
	out.VendorPaid, out.VendorWithheld, out.VendorSettled, out.VendorOpen = m(paid), m(withheld), m(settled), m(open)
	out.Overdue, out.DueSoon, out.Later, out.NoDate = m(overdue), m(soon), m(later), m(nodate)
	out.Billed, out.Received, out.ClientWithheld = m(billed), m(received), m(cwithheld)
	out.ClientOwes = m(billed - received - cwithheld)
	out.Unbilled = m(billable - billed)
	out.Cash = m(received - paid - withheld)
	out.CashAfterDue = m(received - paid - withheld - overdue - soon)
	out.SpendAheadOfBill = m(max(settled-billed, 0))

	w := func(format string, args ...any) { out.Warnings = append(out.Warnings, fmt.Sprintf(format, args...)) }
	if len(out.Lines) == 0 {
		w("no budget lines yet: every figure below is nought because nothing has been entered, not because nothing is owed")
	}
	if billable == 0 && len(out.Lines) > 0 {
		w("no line has a client price, so there is no margin to work out: enter what the client pays, line by line or as one no-cost package line")
	}
	if estimates > 0 {
		w("the margin is provisional: %d line(s) are estimates with no contract yet", estimates)
	}
	if unpriced > 0 {
		w("%d line(s) have no cost entered at all and count as nought", unpriced)
	}
	if overdue > 0 {
		w("%s owed to vendors is past its due date", Format(c, overdue))
	}
	if nodate > 0 {
		w("%s owed to vendors has no due date set, so the calendar cannot warn you about it", Format(c, nodate))
	}
	if settled > billed {
		w("you have paid vendors %s more than you have billed the client", Format(c, settled-billed))
	}
	if out.Cash.Minor < 0 {
		w("you are funding this event: %s more has gone out than has come in", Format(c, -out.Cash.Minor))
	}
	if billable-billed < 0 {
		w("you have billed %s more than the client prices on the budget add up to", Format(c, billed-billable))
	}
	if out.ClientOwes.Minor < 0 {
		w("the client has paid %s more than has been billed: record the bill for it", Format(c, -out.ClientOwes.Minor))
	}
	if cwithheld > 0 {
		w("the client withheld %s in tax from their payments: it counts against what they owe, not as cash", Format(c, cwithheld))
	}
	out.LookAlikes = lookAlikes(b.LinesOf(id))
	for _, group := range out.LookAlikes {
		w("these vendor names look like one vendor typed differently: %s", strings.Join(group, " / "))
	}
	return out, nil
}

func lookAlikes(lines []Line) [][]string {
	byKey := map[string][]string{}
	var keys []string
	for _, l := range lines {
		if l.Vendor == "" {
			continue
		}
		k := NameKey(l.Vendor)
		if _, seen := byKey[k]; !seen {
			keys = append(keys, k)
		}
		if !contains(byKey[k], l.Vendor) {
			byKey[k] = append(byKey[k], l.Vendor)
		}
	}
	out := [][]string{}
	for _, k := range keys {
		if len(byKey[k]) > 1 {
			out = append(out, byKey[k])
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ---------- the payment calendar ----------

// CalendarItem is one open amount owed to a vendor.
type CalendarItem struct {
	EventID   string `json:"eventId"`
	EventName string `json:"eventName"`
	Closed    bool   `json:"closed"`
	LineID    string `json:"lineId"`
	Category  string `json:"category"`
	Vendor    string `json:"vendor"`
	Contract  bool   `json:"contracted"`
	Slot
}

// CurrencyTotals are the calendar's sums for one currency.
type CurrencyTotals struct {
	Currency Currency `json:"currency"`
	Overdue  Money    `json:"overdue"`
	DueSoon  Money    `json:"dueSoon"`
	Later    Money    `json:"later"`
	NoDate   Money    `json:"noDate"`
}

// Calendar is every open vendor amount across every event, closed ones
// included — a closed event with a balance unpaid is exactly the payment that
// slips.
type Calendar struct {
	AsOf      Date             `json:"asOf"`
	Until     Date             `json:"until"`
	Horizon   int              `json:"horizon"`
	Overdue   []CalendarItem   `json:"overdue"`
	DueSoon   []CalendarItem   `json:"dueSoon"`
	Later     []CalendarItem   `json:"later"`
	NoDate    []CalendarItem   `json:"noDate"`
	NoAmount  []CalendarItem   `json:"noAmount"`
	Totals    []CurrencyTotals `json:"totals"`
	Events    int              `json:"events"`
	Lines     int              `json:"lines"`
	Estimates int              `json:"estimates"`
	Headline  string           `json:"headline"`
}

// Calendar builds the payment calendar as of a day, with a horizon in days.
func (b *Book) Calendar(asOf Date, horizon int) (Calendar, error) {
	if horizon < 0 || horizon > MaxHorizon {
		return Calendar{}, fmt.Errorf("the window must be 0 to %d days", MaxHorizon)
	}
	cal := Calendar{AsOf: asOf, Until: AddDays(asOf, horizon), Horizon: horizon, Overdue: []CalendarItem{},
		DueSoon: []CalendarItem{}, Later: []CalendarItem{}, NoDate: []CalendarItem{}, NoAmount: []CalendarItem{}, Totals: []CurrencyTotals{}}
	totals := map[Currency]*CurrencyTotals{}
	for _, ev := range b.Events {
		cal.Events++
		t := totals[ev.Currency]
		if t == nil {
			t = &CurrencyTotals{Currency: ev.Currency, Overdue: Money{0, ev.Currency}, DueSoon: Money{0, ev.Currency},
				Later: Money{0, ev.Currency}, NoDate: Money{0, ev.Currency}}
			totals[ev.Currency] = t
		}
		for _, l := range b.LinesOf(ev.ID) {
			if l.NoCost {
				continue
			}
			cal.Lines++
			if !l.Contracted {
				cal.Estimates++
			}
			v := b.lineView(l, ev.Currency, asOf, horizon)
			for _, s := range v.Slots {
				item := CalendarItem{EventID: ev.ID, EventName: ev.Name, Closed: ev.Closed, LineID: l.ID,
					Category: l.Category, Vendor: l.Vendor, Contract: l.Contracted, Slot: s}
				switch s.State {
				case StateOverdue:
					cal.Overdue = append(cal.Overdue, item)
					t.Overdue.Minor += s.Open.Minor
				case StateDueSoon:
					cal.DueSoon = append(cal.DueSoon, item)
					t.DueSoon.Minor += s.Open.Minor
				case StateLater:
					cal.Later = append(cal.Later, item)
					t.Later.Minor += s.Open.Minor
				case StateNoDate:
					cal.NoDate = append(cal.NoDate, item)
					t.NoDate.Minor += s.Open.Minor
				case StateNoAmount:
					cal.NoAmount = append(cal.NoAmount, item)
				}
			}
		}
	}
	byDue := func(list []CalendarItem) {
		sort.SliceStable(list, func(i, j int) bool { return list[i].Due.Before(list[j].Due) })
	}
	byDue(cal.Overdue)
	byDue(cal.DueSoon)
	byDue(cal.Later)
	for _, t := range totals {
		cal.Totals = append(cal.Totals, *t)
	}
	sort.Slice(cal.Totals, func(i, j int) bool { return cal.Totals[i].Currency < cal.Totals[j].Currency })

	switch {
	case cal.Events == 0:
		cal.Headline = "No events entered yet — the calendar is empty because there is nothing in it, not because nothing is owed."
	case cal.Lines == 0:
		cal.Headline = "No vendor cost lines entered yet — nothing can fall due until you add them."
	case len(cal.Overdue) > 0:
		cal.Headline = fmt.Sprintf("%d vendor amount(s) are past their due date.", len(cal.Overdue))
	case len(cal.DueSoon) > 0:
		cal.Headline = fmt.Sprintf("Nothing overdue. %d vendor amount(s) fall due by %s.", len(cal.DueSoon), cal.Until)
	default:
		cal.Headline = fmt.Sprintf("Nothing overdue and nothing due by %s, among the dated amounts on %d line(s).", cal.Until, cal.Lines)
	}
	if n := len(cal.NoDate) + len(cal.NoAmount); n > 0 {
		cal.Headline += fmt.Sprintf(" %d amount(s) have no due date or no amount, and cannot be warned about — see below.", n)
	}
	return cal, nil
}

// ---------- all events ----------

// PortfolioRow is one event's headline figures.
type PortfolioRow struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Client           string   `json:"client"`
	Date             Date     `json:"date"`
	Currency         Currency `json:"currency"`
	Closed           bool     `json:"closed"`
	TaxLabel         string   `json:"taxLabel"`
	Billable         Money    `json:"billable"`
	Cost             Money    `json:"cost"`
	Margin           Money    `json:"margin"`
	MarginPct        string   `json:"marginPct"`
	Provisional      bool     `json:"provisional"`
	Billed           Money    `json:"billed"`
	Received         Money    `json:"received"`
	VendorSettled    Money    `json:"vendorSettled"`
	VendorOpen       Money    `json:"vendorOpen"`
	ClientOwes       Money    `json:"clientOwes"`
	Overdue          Money    `json:"overdue"`
	DueSoon          Money    `json:"dueSoon"`
	Cash             Money    `json:"cash"`
	CashAfterDue     Money    `json:"cashAfterDue"`
	SpendAheadOfBill Money    `json:"spendAheadOfBill"`
	Warnings         int      `json:"warnings"`
}

// PortfolioTotals sums the running events of one currency.
type PortfolioTotals struct {
	Currency     Currency `json:"currency"`
	Events       int      `json:"events"`
	Provisional  int      `json:"provisional"`
	Billable     Money    `json:"billable"`
	Cost         Money    `json:"cost"`
	Margin       Money    `json:"margin"`
	MarginPct    string   `json:"marginPct"`
	Cash         Money    `json:"cash"`
	Overdue      Money    `json:"overdue"`
	DueSoon      Money    `json:"dueSoon"`
	CashAfterDue Money    `json:"cashAfterDue"`
	VendorOpen   Money    `json:"vendorOpen"`
	ClientOwes   Money    `json:"clientOwes"`
}

// Portfolio is the live view across every event.
type Portfolio struct {
	AsOf    Date              `json:"asOf"`
	Horizon int               `json:"horizon"`
	Running []PortfolioRow    `json:"running"`
	Closed  []PortfolioRow    `json:"closed"` // closed events that still have money open either way
	Totals  []PortfolioTotals `json:"totals"` // running events only, one per currency
}

// Portfolio builds the all-events view.
func (b *Book) Portfolio(asOf Date, horizon int) (Portfolio, error) {
	if horizon < 0 || horizon > MaxHorizon {
		return Portfolio{}, fmt.Errorf("the window must be 0 to %d days", MaxHorizon)
	}
	out := Portfolio{AsOf: asOf, Horizon: horizon, Running: []PortfolioRow{}, Closed: []PortfolioRow{}, Totals: []PortfolioTotals{}}
	totals := map[Currency]*PortfolioTotals{}
	for _, ev := range b.Events {
		v, err := b.EventView(ev.ID, asOf, horizon)
		if err != nil {
			return Portfolio{}, err
		}
		row := PortfolioRow{ID: ev.ID, Name: ev.Name, Client: ev.Client, Date: ev.Date, Currency: ev.Currency, Closed: ev.Closed,
			TaxLabel: v.TaxLabel, Billable: v.Billable, Cost: v.Cost, Margin: v.Margin, MarginPct: v.MarginPct, Provisional: v.Provisional,
			Billed: v.Billed, Received: v.Received, VendorSettled: v.VendorSettled, VendorOpen: v.VendorOpen, ClientOwes: v.ClientOwes,
			Overdue: v.Overdue, DueSoon: v.DueSoon, Cash: v.Cash, CashAfterDue: v.CashAfterDue,
			SpendAheadOfBill: v.SpendAheadOfBill, Warnings: len(v.Warnings)}
		if ev.Closed {
			if v.VendorOpen.Minor != 0 || v.ClientOwes.Minor != 0 {
				out.Closed = append(out.Closed, row)
			}
			continue
		}
		out.Running = append(out.Running, row)
		c := ev.Currency
		t := totals[c]
		if t == nil {
			z := Money{0, c}
			t = &PortfolioTotals{Currency: c, Billable: z, Cost: z, Margin: z, Cash: z, Overdue: z, DueSoon: z, CashAfterDue: z, VendorOpen: z, ClientOwes: z}
			totals[c] = t
		}
		t.Events++
		if v.Provisional {
			t.Provisional++
		}
		t.Billable.Minor += v.Billable.Minor
		t.Cost.Minor += v.Cost.Minor
		t.Margin.Minor += v.Margin.Minor
		t.Cash.Minor += v.Cash.Minor
		t.Overdue.Minor += v.Overdue.Minor
		t.DueSoon.Minor += v.DueSoon.Minor
		t.CashAfterDue.Minor += v.CashAfterDue.Minor
		t.VendorOpen.Minor += v.VendorOpen.Minor
		t.ClientOwes.Minor += v.ClientOwes.Minor
	}
	for _, t := range totals {
		t.MarginPct, _ = Percent(t.Margin.Minor, t.Billable.Minor)
		out.Totals = append(out.Totals, *t)
	}
	sort.Slice(out.Totals, func(i, j int) bool { return out.Totals[i].Currency < out.Totals[j].Currency })
	sort.SliceStable(out.Running, func(i, j int) bool { return out.Running[i].Date.Before(out.Running[j].Date) })
	return out, nil
}
