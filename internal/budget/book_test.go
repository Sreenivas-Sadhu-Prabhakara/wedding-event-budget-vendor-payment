package budget

import (
	"errors"
	"math/rand"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2027, 2, 1, 10, 0, 0, 0, time.UTC)

func rs(n int64) int64 { return n * 100 } // whole rupees or pesos to minor units

func newEvent(t *testing.T, b *Book, cur Currency) Event {
	t.Helper()
	ev, err := b.PutEvent(Event{Name: "Mehta–Iyer wedding", Client: "Mehta family", Date: MustDate("2027-03-14"), Currency: cur, TaxBasis: TaxIncluded})
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func putLine(t *testing.T, b *Book, l Line) Line {
	t.Helper()
	saved, _, err := b.PutLine(l, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func pay(t *testing.T, b *Book, ev Event, line Line, date string, amount, withheld int64) Entry {
	t.Helper()
	e, _, err := b.Record(Entry{Kind: VendorPayment, EventID: ev.ID, LineID: line.ID, Date: MustDate(date), AmountMinor: amount, WithheldMinor: withheld},
		true, MustDate("2027-02-01"), now)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func record(t *testing.T, b *Book, ev Event, kind Kind, date string, amount, withheld int64) Entry {
	t.Helper()
	e, _, err := b.Record(Entry{Kind: kind, EventID: ev.ID, Date: MustDate(date), AmountMinor: amount, WithheldMinor: withheld},
		true, MustDate("2027-02-01"), now)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func decor(ev Event) Line {
	return Line{EventID: ev.ID, Category: "Decor", Vendor: "Phoolwala Decorators", Contracted: true, ContractMinor: rs(300000),
		ClientPriceMinor: rs(360000), Installments: []Installment{
			{Label: "Advance", Due: MustDate("2027-01-10"), AmountMinor: rs(100000)},
			{Label: "Second part", Due: MustDate("2027-02-10"), AmountMinor: rs(100000)},
			{Label: "Balance", Due: MustDate("2027-03-14"), AmountMinor: rs(100000)},
		}}
}

func slotByLabel(t *testing.T, v LineView, label string) Slot {
	t.Helper()
	for _, s := range v.Slots {
		if s.Label == label {
			return s
		}
	}
	t.Fatalf("no slot %q in %+v", label, v.Slots)
	return Slot{}
}

// Misleading way 2: a balance shown wrong after part payments.
func TestPaymentsSettleInstalmentsEarliestFirst(t *testing.T) {
	b := &Book{}
	ev := newEvent(t, b, INR)
	line := putLine(t, b, decor(ev))
	pay(t, b, ev, line, "2027-01-09", rs(60000), 0)
	pay(t, b, ev, line, "2027-01-20", rs(70000), 0)

	v, err := b.EventView(ev.ID, MustDate("2027-02-01"), 14)
	if err != nil {
		t.Fatal(err)
	}
	lv := v.Lines[0]
	if s := slotByLabel(t, lv, "Advance"); s.State != StatePaid || s.Open.Minor != 0 {
		t.Errorf("advance should be paid, got %+v", s)
	}
	second := slotByLabel(t, lv, "Second part")
	if second.State != StateDueSoon || second.Open.Minor != rs(70000) || second.Settled.Minor != rs(30000) {
		t.Errorf("second part should be due soon with 70,000 open, got %+v", second)
	}
	if s := slotByLabel(t, lv, "Balance"); s.State != StateLater || s.Open.Minor != rs(100000) {
		t.Errorf("balance should be later, got %+v", s)
	}
	if lv.Outstanding.Minor != rs(170000) || v.DueSoon.Minor != rs(70000) || v.Later.Minor != rs(100000) || v.Overdue.Minor != 0 {
		t.Errorf("totals wrong: outstanding %d due soon %d later %d overdue %d", lv.Outstanding.Minor, v.DueSoon.Minor, v.Later.Minor, v.Overdue.Minor)
	}

	// Eleven days later the second part is overdue by one day.
	v, _ = b.EventView(ev.ID, MustDate("2027-02-11"), 14)
	second = slotByLabel(t, v.Lines[0], "Second part")
	if second.State != StateOverdue || second.DaysLate != 1 {
		t.Errorf("second part should be one day overdue, got %+v", second)
	}
	// On its due date it is due, not overdue.
	v, _ = b.EventView(ev.ID, MustDate("2027-02-10"), 0)
	if s := slotByLabel(t, v.Lines[0], "Second part"); s.State != StateDueSoon {
		t.Errorf("on the due date the instalment is due, not overdue: %+v", s)
	}
}

// Misleading way 2: tax withheld from a vendor counted as still owed — or as cash kept.
func TestWithheldTaxSettlesTheVendorButIsNotCash(t *testing.T) {
	b := &Book{}
	ev := newEvent(t, b, INR)
	line := putLine(t, b, decor(ev))
	pay(t, b, ev, line, "2027-01-09", rs(98000), rs(2000)) // advance net of tax withheld
	record(t, b, ev, ClientReceipt, "2027-01-05", rs(150000), 0)
	record(t, b, ev, ClientInvoice, "2027-01-05", rs(150000), 0)

	v, _ := b.EventView(ev.ID, MustDate("2027-02-01"), 14)
	if s := slotByLabel(t, v.Lines[0], "Advance"); s.State != StatePaid {
		t.Errorf("an advance paid net of tax withheld must read as paid, got %+v", s)
	}
	if v.VendorPaid.Minor != rs(98000) || v.VendorWithheld.Minor != rs(2000) || v.VendorSettled.Minor != rs(100000) {
		t.Errorf("paid/withheld/settled = %d/%d/%d", v.VendorPaid.Minor, v.VendorWithheld.Minor, v.VendorSettled.Minor)
	}
	// Cash: 1,50,000 in − 98,000 to the vendor − 2,000 owed to the tax office.
	if v.Cash.Minor != rs(50000) {
		t.Errorf("cash = %d, want 50,000: withheld tax is not the planner's to keep", v.Cash.Minor)
	}
}

// Misleading way 2: a void or a correction recorded late changes the totals
// differently from one recorded in order.
func TestReplayOrderDoesNotChangeTotals(t *testing.T) {
	b := &Book{}
	ev := newEvent(t, b, INR)
	line := putLine(t, b, decor(ev))
	wrong := pay(t, b, ev, line, "2027-01-09", rs(10000), 0) // typed 10,000 for 1,00,000
	pay(t, b, ev, line, "2027-01-25", rs(50000), 0)
	record(t, b, ev, ClientInvoice, "2027-01-02", rs(200000), 0)
	record(t, b, ev, ClientReceipt, "2027-01-03", rs(180000), rs(2000))
	if _, err := b.VoidEntry(wrong.ID, "typed 10,000 for 1,00,000", MustDate("2027-02-01"), now); err != nil {
		t.Fatal(err)
	}
	pay(t, b, ev, line, "2027-01-09", rs(100000), 0) // the correction, recorded last but dated first

	want, _ := b.EventView(ev.ID, MustDate("2027-02-01"), 14)
	if want.VendorSettled.Minor != rs(150000) {
		t.Fatalf("settled = %d, want 1,50,000 (the voided 10,000 must not count)", want.VendorSettled.Minor)
	}
	r := rand.New(rand.NewSource(7))
	for i := 0; i < 50; i++ {
		shuffled := *b
		shuffled.Entries = append([]Entry{}, b.Entries...)
		r.Shuffle(len(shuffled.Entries), func(i, j int) { shuffled.Entries[i], shuffled.Entries[j] = shuffled.Entries[j], shuffled.Entries[i] })
		got, _ := shuffled.EventView(ev.ID, MustDate("2027-02-01"), 14)
		if got.VendorSettled != want.VendorSettled || got.Cash != want.Cash || got.Overdue != want.Overdue ||
			got.DueSoon != want.DueSoon || got.ClientOwes != want.ClientOwes || got.Margin != want.Margin {
			t.Fatalf("shuffle %d changed the totals", i)
		}
	}
}

func TestEntriesAreAppendOnly(t *testing.T) {
	b := &Book{}
	ev := newEvent(t, b, INR)
	line := putLine(t, b, decor(ev))
	e := pay(t, b, ev, line, "2027-01-09", rs(1000), 0)
	if _, err := b.VoidEntry(e.ID, "", MustDate("2027-02-01"), now); err == nil {
		t.Error("a void without a reason was accepted")
	}
	v, err := b.VoidEntry(e.ID, "wrong line", MustDate("2027-02-01"), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.VoidEntry(e.ID, "again", MustDate("2027-02-01"), now); err == nil {
		t.Error("an entry was voided twice")
	}
	if _, err := b.VoidEntry(v.ID, "undo", MustDate("2027-02-01"), now); err == nil {
		t.Error("a void was voided")
	}
	if len(b.Entries) != 2 {
		t.Errorf("the voided entry must stay in the log: %d entries", len(b.Entries))
	}
	log := b.Log(ev.ID)
	if len(log) != 2 || log[1].VoidedBy != v.ID && log[0].VoidedBy != v.ID {
		t.Errorf("the log must show the original marked voided: %+v", log)
	}
	if err := b.RemoveLine(line.ID); err == nil {
		t.Error("a line with money against it, even voided, was deleted")
	}
	if err := b.RemoveEvent(ev.ID); err == nil {
		t.Error("an event with money on it was deleted")
	}
	if _, _, err := b.Record(Entry{Kind: ClientReceipt, EventID: ev.ID, Date: MustDate("2027-02-02"), AmountMinor: 1}, true, MustDate("2027-02-01"), now); err == nil {
		t.Error("money dated after today was accepted")
	}
	if e.RecordedAt != now || e.Date != MustDate("2027-01-09") {
		t.Error("recording time and the date the money moved must be kept apart")
	}
}

func TestDuplicateAndOverpaymentNeedConfirming(t *testing.T) {
	b := &Book{}
	ev := newEvent(t, b, INR)
	line := putLine(t, b, decor(ev))
	pay(t, b, ev, line, "2027-01-09", rs(100000), 0)
	again := Entry{Kind: VendorPayment, EventID: ev.ID, LineID: line.ID, Date: MustDate("2027-01-09"), AmountMinor: rs(100000)}
	_, warnings, err := b.Record(again, false, MustDate("2027-02-01"), now)
	if !errors.Is(err, ErrNeedsConfirm) || len(warnings) == 0 || !strings.Contains(warnings[0], "repeat") {
		t.Fatalf("a repeat payment was not held for confirmation: %v %v", err, warnings)
	}
	if len(b.Entries) != 1 {
		t.Fatal("the unconfirmed repeat was saved")
	}
	over := Entry{Kind: VendorPayment, EventID: ev.ID, LineID: line.ID, Date: MustDate("2027-01-20"), AmountMinor: rs(250000)}
	_, warnings, err = b.Record(over, false, MustDate("2027-02-01"), now)
	if !errors.Is(err, ErrNeedsConfirm) || !strings.Contains(strings.Join(warnings, " "), "more than its contract amount") {
		t.Fatalf("an overpayment was not held: %v %v", err, warnings)
	}
	if _, _, err := b.Record(over, true, MustDate("2027-02-01"), now); err != nil {
		t.Fatal(err)
	}
	v, _ := b.EventView(ev.ID, MustDate("2027-02-01"), 14)
	lv := v.Lines[0]
	// Misleading way 3: the margin must use what was actually paid, not the contract.
	if lv.Overpaid.Minor != rs(50000) || lv.Cost.Minor != rs(350000) || lv.Margin.Minor != rs(10000) {
		t.Errorf("overpaid %d cost %d margin %d", lv.Overpaid.Minor, lv.Cost.Minor, lv.Margin.Minor)
	}
}

// Misleading way 3: a margin that looks good because costs are missing.
func TestMarginIsProvisionalWhileCostsAreEstimatesOrMissing(t *testing.T) {
	b := &Book{}
	ev := newEvent(t, b, INR)
	putLine(t, b, decor(ev))
	putLine(t, b, Line{EventID: ev.ID, Category: "Planning fee", NoCost: true, ClientPriceMinor: rs(150000)})
	v, _ := b.EventView(ev.ID, MustDate("2027-02-01"), 14)
	if v.Provisional || v.Margin.Minor != rs(210000) || v.MarginPct != "41.2%" {
		t.Errorf("all-contracted margin: provisional %t margin %d pct %s", v.Provisional, v.Margin.Minor, v.MarginPct)
	}
	// Add a catering line someone has not priced yet.
	putLine(t, b, Line{EventID: ev.ID, Category: "Catering", ClientPriceMinor: rs(500000)})
	v, _ = b.EventView(ev.ID, MustDate("2027-02-01"), 14)
	all := strings.Join(v.Warnings, "\n")
	if !v.Provisional || !strings.Contains(all, "provisional") || !strings.Contains(all, "no cost entered") {
		t.Errorf("an unpriced cost line must make the margin provisional and say so: %v", v.Warnings)
	}
	cal, _ := b.Calendar(MustDate("2027-02-01"), 14)
	if len(cal.NoAmount) != 1 || cal.NoAmount[0].Category != "Catering" {
		t.Errorf("the calendar must list the unpriced line: %+v", cal.NoAmount)
	}
	// No client price anywhere: no margin percentage at all.
	b2 := &Book{}
	ev2 := newEvent(t, b2, PHP)
	putLine(t, b2, Line{EventID: ev2.ID, Category: "Venue", Vendor: "Hacienda", Contracted: true, ContractMinor: rs(80000)})
	v2, _ := b2.EventView(ev2.ID, MustDate("2027-02-01"), 14)
	if v2.MarginPct != "" || !v2.Provisional {
		t.Errorf("no client price must give no margin percentage, got %q", v2.MarginPct)
	}
}

// Misleading way 1: a calendar that reads "nothing due" while money is owed.
func TestCalendarNeverHidesAnOpenAmount(t *testing.T) {
	b := &Book{}
	cal, _ := b.Calendar(MustDate("2027-02-01"), 14)
	if !strings.Contains(cal.Headline, "not because nothing is owed") {
		t.Errorf("an empty book must not read as all clear: %q", cal.Headline)
	}
	ev := newEvent(t, b, INR)
	// Contracted 2,00,000 with only a 50,000 advance scheduled: 1,50,000 has no date.
	line := putLine(t, b, Line{EventID: ev.ID, Category: "Photography", Vendor: "Lens & Light", Contracted: true, ContractMinor: rs(200000),
		Installments: []Installment{{Label: "Advance", Due: MustDate("2027-01-05"), AmountMinor: rs(50000)}}})
	pay(t, b, ev, line, "2027-01-05", rs(50000), 0)
	// A far-off balance on another line, beyond the horizon.
	putLine(t, b, Line{EventID: ev.ID, Category: "Band", Vendor: "Dhol Brothers", Contracted: true, ContractMinor: rs(40000),
		Installments: []Installment{{Label: "Balance", Due: MustDate("2027-06-01"), AmountMinor: rs(40000)}}})
	// A closed event that still owes a vendor.
	old, _ := b.PutEvent(Event{Name: "Reception", Currency: INR, TaxBasis: TaxIncluded})
	putLine(t, b, Line{EventID: old.ID, Category: "Tent", Vendor: "Shamiana", Contracted: true, ContractMinor: rs(30000),
		Installments: []Installment{{Label: "Balance", Due: MustDate("2026-12-01"), AmountMinor: rs(30000)}}})
	old.Closed = true
	if _, err := b.PutEvent(old); err != nil {
		t.Fatal(err)
	}

	cal, _ = b.Calendar(MustDate("2027-02-01"), 14)
	if len(cal.NoDate) != 1 || cal.NoDate[0].Open.Minor != rs(150000) {
		t.Errorf("the unscheduled 1,50,000 must be listed: %+v", cal.NoDate)
	}
	if len(cal.Later) != 1 || cal.Later[0].Vendor != "Dhol Brothers" {
		t.Errorf("an amount beyond the horizon must still be listed: %+v", cal.Later)
	}
	if len(cal.Overdue) != 1 || !cal.Overdue[0].Closed || cal.Overdue[0].DaysLate != 62 {
		t.Errorf("a closed event's unpaid balance must show as overdue: %+v", cal.Overdue)
	}
	if !strings.Contains(cal.Headline, "past their due date") || !strings.Contains(cal.Headline, "no due date") {
		t.Errorf("headline: %q", cal.Headline)
	}
	p, _ := b.Portfolio(MustDate("2027-02-01"), 14)
	if len(p.Closed) != 1 || p.Closed[0].VendorOpen.Minor != rs(30000) {
		t.Errorf("the closed event with money open must be listed: %+v", p.Closed)
	}
}

// Misleading way 4: rupees and pesos added together.
func TestTotalsAreKeptPerCurrency(t *testing.T) {
	b := &Book{}
	in := newEvent(t, b, INR)
	ph := newEvent(t, b, PHP)
	putLine(t, b, Line{EventID: in.ID, Category: "Venue", Vendor: "Palace", Contracted: true, ContractMinor: rs(100000), ClientPriceMinor: rs(120000),
		Installments: []Installment{{Due: MustDate("2027-01-01"), AmountMinor: rs(100000)}}})
	putLine(t, b, Line{EventID: ph.ID, Category: "Venue", Vendor: "Hacienda", Contracted: true, ContractMinor: rs(50000), ClientPriceMinor: rs(70000),
		Installments: []Installment{{Due: MustDate("2027-01-01"), AmountMinor: rs(50000)}}})
	cal, _ := b.Calendar(MustDate("2027-02-01"), 14)
	if len(cal.Totals) != 2 || cal.Totals[0].Currency != INR || cal.Totals[0].Overdue.Minor != rs(100000) ||
		cal.Totals[1].Currency != PHP || cal.Totals[1].Overdue.Minor != rs(50000) {
		t.Errorf("calendar totals mixed currencies: %+v", cal.Totals)
	}
	p, _ := b.Portfolio(MustDate("2027-02-01"), 14)
	if len(p.Totals) != 2 || p.Totals[0].Margin.Minor != rs(20000) || p.Totals[1].Margin.Minor != rs(20000) {
		t.Errorf("portfolio totals mixed currencies: %+v", p.Totals)
	}
	// A currency cannot be swapped under existing amounts.
	in.Currency = PHP
	if _, err := b.PutEvent(in); err == nil {
		t.Error("an event's currency changed under its amounts")
	}
}

// Misleading way 5: vendor spend running ahead of client billing, unseen.
func TestBillingDriftIsShown(t *testing.T) {
	b := &Book{}
	ev := newEvent(t, b, INR)
	line := putLine(t, b, decor(ev))
	pay(t, b, ev, line, "2027-01-09", rs(100000), 0)
	pay(t, b, ev, line, "2027-01-30", rs(100000), 0)
	record(t, b, ev, ClientInvoice, "2027-01-02", rs(120000), 0)
	record(t, b, ev, ClientReceipt, "2027-01-04", rs(108000), rs(12000)) // client deducted tax
	v, _ := b.EventView(ev.ID, MustDate("2027-02-01"), 14)
	if v.SpendAheadOfBill.Minor != rs(80000) {
		t.Errorf("spend ahead of billing = %d, want 80,000", v.SpendAheadOfBill.Minor)
	}
	if v.ClientOwes.Minor != 0 {
		t.Errorf("the client paid the bill net of tax: owes %d", v.ClientOwes.Minor)
	}
	if v.Unbilled.Minor != rs(240000) {
		t.Errorf("unbilled = %d", v.Unbilled.Minor)
	}
	if v.Cash.Minor != rs(-92000) || v.CashAfterDue.Minor != rs(-92000) {
		t.Errorf("cash %d after due %d, want -92,000 (the second part is paid early)", v.Cash.Minor, v.CashAfterDue.Minor)
	}
	all := strings.Join(v.Warnings, "\n")
	for _, want := range []string{"more than you have billed", "you are funding this event", "withheld"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing warning %q in %v", want, v.Warnings)
		}
	}
}

// Trap 20: one vendor typed two ways.
func TestLookAlikeVendors(t *testing.T) {
	b := &Book{}
	ev := newEvent(t, b, INR)
	putLine(t, b, Line{EventID: ev.ID, Category: "Lunch", Vendor: "Sharma Caterers", Contracted: true, ContractMinor: rs(1000)})
	putLine(t, b, Line{EventID: ev.ID, Category: "Dinner", Vendor: "sharma-caterers.", Contracted: true, ContractMinor: rs(1000)})
	putLine(t, b, Line{EventID: ev.ID, Category: "Sweets", Vendor: "Sharma Caterers", Contracted: true, ContractMinor: rs(1000)})
	v, _ := b.EventView(ev.ID, MustDate("2027-02-01"), 14)
	if len(v.LookAlikes) != 1 || len(v.LookAlikes[0]) != 2 {
		t.Errorf("look-alikes: %+v", v.LookAlikes)
	}
}

// Trap 15 and 24: a master value changed under payments leaves a trace and a warning.
func TestLineEditsAreTracedAndWarn(t *testing.T) {
	b := &Book{}
	ev := newEvent(t, b, INR)
	line := putLine(t, b, decor(ev))
	pay(t, b, ev, line, "2027-01-09", rs(100000), 0)
	pay(t, b, ev, line, "2027-01-25", rs(100000), 0)
	line.ContractMinor = rs(150000)
	line.Installments = []Installment{{Label: "All", Due: MustDate("2027-01-10"), AmountMinor: rs(150000)}}
	saved, warnings, err := b.PutLine(line, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "₹2,00,000.00") {
		t.Errorf("cutting a contract below what was paid must warn: %v", warnings)
	}
	h := saved.History[len(saved.History)-2].What + saved.History[len(saved.History)-1].What
	if !strings.Contains(h, "₹3,00,000.00 → ₹1,50,000.00") || !strings.Contains(h, "instalments") {
		t.Errorf("history did not record the change: %+v", saved.History)
	}
	// Instalments larger than the contract are refused.
	line.Installments = []Installment{{Due: MustDate("2027-01-10"), AmountMinor: rs(150001)}}
	if _, _, err := b.PutLine(line, now); err == nil {
		t.Error("instalments over the contract amount were accepted")
	}
	// A no-cost line cannot carry a vendor or instalments.
	if _, _, err := b.PutLine(Line{EventID: ev.ID, Category: "Fee", NoCost: true, ClientPriceMinor: 1, Vendor: "X"}, now); err == nil {
		t.Error("a no-cost line with a vendor was accepted")
	}
}

func TestEventValidation(t *testing.T) {
	b := &Book{}
	if _, err := b.PutEvent(Event{Name: "X", Currency: "INR"}); err == nil {
		t.Error("an event with no tax basis was accepted")
	}
	if _, err := b.PutEvent(Event{Name: " ", Currency: "INR", TaxBasis: TaxExcluded}); err == nil {
		t.Error("an unnamed event was accepted")
	}
	ev := newEvent(t, b, INR)
	if err := b.RemoveEvent(ev.ID); err != nil {
		t.Errorf("an empty event could not be removed: %v", err)
	}
}
