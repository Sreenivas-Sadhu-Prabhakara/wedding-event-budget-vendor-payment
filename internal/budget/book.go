package budget

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Book is everything the planner keeps: events, the budget lines on them, and
// one append-only log of money in and out.
//
// Events and budget lines are the plan, and they can be edited — a contract is
// renegotiated, a vendor is swapped — but every edit to a line's money is
// written into that line's history, so a figure cannot be changed without a
// trace. Money entries are never edited or deleted. A mistake is put right by
// voiding the entry (with a reason) and recording it again; the voided entry
// stays in the log, visibly marked. Every balance, margin and cash figure is
// worked out by replaying the log, never stored.
type Book struct {
	Events  []Event `json:"events"`
	Lines   []Line  `json:"lines"`
	Entries []Entry `json:"entries"`
	Seq     int     `json:"seq"` // the last id number issued
}

// TaxBasis records whether the amounts on an event are typed including GST /
// VAT or excluding it. The tool computes no tax: it only needs every amount on
// one event to be on the same basis, or the margin is wrong.
type TaxBasis string

const (
	TaxIncluded TaxBasis = "incl"
	TaxExcluded TaxBasis = "excl"
)

// Event is one wedding, function or show.
type Event struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Client   string   `json:"client"`
	Date     Date     `json:"date"`
	Currency Currency `json:"currency"`
	TaxBasis TaxBasis `json:"taxBasis"`
	Closed   bool     `json:"closed"`
}

// Line is one budget line on an event: decor, catering, photography, venue.
//
// A line is either an estimate (no contract signed yet) or contracted. Its
// cost basis is the contract amount once contracted, the estimate until then.
// NoCost marks a line that carries client price and no vendor cost at all —
// the planner's own fee, a package price — so that a cost line someone forgot
// to price is never mistaken for one that costs nothing.
type Line struct {
	ID               string        `json:"id"`
	EventID          string        `json:"eventId"`
	Category         string        `json:"category"`
	Vendor           string        `json:"vendor"`
	NoCost           bool          `json:"noCost"`
	EstimateMinor    int64         `json:"estimateMinor"`
	Contracted       bool          `json:"contracted"`
	ContractMinor    int64         `json:"contractMinor"`
	ClientPriceMinor int64         `json:"clientPriceMinor"`
	Installments     []Installment `json:"installments"`
	History          []Change      `json:"history"`
}

// Installment is one dated part of what a line costs: the advance, the second
// part, the balance on the day.
type Installment struct {
	Label       string `json:"label"`
	Due         Date   `json:"due"`
	AmountMinor int64  `json:"amountMinor"`
}

// Change is one edit to a line, kept so the plan has a trail.
type Change struct {
	At   time.Time `json:"at"`
	What string    `json:"what"`
}

// Kind is what a money entry records.
type Kind string

const (
	VendorPayment Kind = "vendor_payment" // money paid out to a vendor against a line
	ClientInvoice Kind = "client_invoice" // an amount billed to the client
	ClientReceipt Kind = "client_receipt" // money received from the client
	Void          Kind = "void"           // cancels an earlier entry, with a reason
)

// ParseKind refuses anything but the three kinds a person can record.
func ParseKind(raw string) (Kind, error) {
	switch k := Kind(strings.TrimSpace(raw)); k {
	case VendorPayment, ClientInvoice, ClientReceipt:
		return k, nil
	}
	return "", fmt.Errorf("%q is not something this tool records: use vendor_payment, client_invoice or client_receipt", raw)
}

// Label is the plain name of a kind.
func (k Kind) Label() string {
	switch k {
	case VendorPayment:
		return "Paid to vendor"
	case ClientInvoice:
		return "Billed to client"
	case ClientReceipt:
		return "Received from client"
	case Void:
		return "Void"
	}
	return string(k)
}

// Entry is one line of the money log.
//
// Date is the day the money moved or the bill went out, as the planner says.
// RecordedAt is when it was typed into this tool, set by the tool. They are
// separate on purpose: a cash payment made on Saturday and entered on Monday
// keeps both facts.
//
// WithheldMinor is tax deducted at source on this payment — TDS in India,
// expanded withholding tax in the Philippines — typed by the planner, never
// worked out by the tool. On a vendor payment it settles the vendor's bill
// alongside the cash, but it is still money the planner owes the tax office.
// On a client receipt it is what the client deducted from what they paid.
type Entry struct {
	ID            string    `json:"id"`
	Kind          Kind      `json:"kind"`
	EventID       string    `json:"eventId"`
	LineID        string    `json:"lineId,omitempty"`
	Date          Date      `json:"date"`
	AmountMinor   int64     `json:"amountMinor"`
	WithheldMinor int64     `json:"withheldMinor"`
	Ref           string    `json:"ref"`
	Voids         string    `json:"voids,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	RecordedAt    time.Time `json:"recordedAt"`
}

// ---------- look-ups ----------

func (b *Book) nextID(prefix string) string {
	b.Seq++
	return prefix + strconv.Itoa(b.Seq)
}

// Event finds an event by id.
func (b *Book) Event(id string) (Event, bool) {
	for _, e := range b.Events {
		if e.ID == id {
			return e, true
		}
	}
	return Event{}, false
}

// Line finds a line by id.
func (b *Book) Line(id string) (Line, bool) {
	for _, l := range b.Lines {
		if l.ID == id {
			return l, true
		}
	}
	return Line{}, false
}

func (b *Book) entry(id string) (Entry, bool) {
	for _, e := range b.Entries {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// LinesOf lists an event's lines in the order they were added.
func (b *Book) LinesOf(eventID string) []Line {
	var out []Line
	for _, l := range b.Lines {
		if l.EventID == eventID {
			out = append(out, l)
		}
	}
	return out
}

// Normalise fills nil slices after a load so the views never meet a nil.
func (b *Book) Normalise() {
	if b.Events == nil {
		b.Events = []Event{}
	}
	if b.Lines == nil {
		b.Lines = []Line{}
	}
	if b.Entries == nil {
		b.Entries = []Entry{}
	}
	for i := range b.Lines {
		if b.Lines[i].Installments == nil {
			b.Lines[i].Installments = []Installment{}
		}
		if b.Lines[i].History == nil {
			b.Lines[i].History = []Change{}
		}
	}
}

// ---------- events ----------

// PutEvent adds an event (empty id) or updates one.
func (b *Book) PutEvent(in Event) (Event, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Client = strings.TrimSpace(in.Client)
	if in.Name == "" {
		return Event{}, errors.New("an event needs a name")
	}
	cur, err := ParseCurrency(string(in.Currency))
	if err != nil {
		return Event{}, err
	}
	in.Currency = cur
	if in.TaxBasis != TaxIncluded && in.TaxBasis != TaxExcluded {
		return Event{}, fmt.Errorf("say whether this event's amounts include GST/VAT or not (got %q)", in.TaxBasis)
	}
	if in.ID == "" {
		in.ID = b.nextID("E")
		b.Events = append(b.Events, in)
		return in, nil
	}
	for i, e := range b.Events {
		if e.ID != in.ID {
			continue
		}
		used := len(b.LinesOf(e.ID)) > 0 || b.hasEntries(e.ID, "")
		if e.Currency != in.Currency && used {
			return Event{}, fmt.Errorf("%s already has amounts in %s: its currency cannot be changed, because every amount on it would silently be read as %s", e.Name, e.Currency, in.Currency)
		}
		if e.TaxBasis != in.TaxBasis && used {
			return Event{}, fmt.Errorf("%s already has amounts typed %s: changing the basis would not change them. Start a new event if the amounts need re-entering", e.Name, e.TaxBasis.Label())
		}
		b.Events[i] = in
		return in, nil
	}
	return Event{}, fmt.Errorf("no event %s", in.ID)
}

// Label is the plain name of a tax basis.
func (t TaxBasis) Label() string {
	if t == TaxIncluded {
		return "including GST/VAT"
	}
	return "excluding GST/VAT"
}

// RemoveEvent deletes an event only while it is empty. One with lines or money
// on it is closed instead, so its history survives.
func (b *Book) RemoveEvent(id string) error {
	if _, ok := b.Event(id); !ok {
		return fmt.Errorf("no event %s", id)
	}
	if len(b.LinesOf(id)) > 0 || b.hasEntries(id, "") {
		return errors.New("this event has budget lines or money recorded: mark it closed instead of deleting it")
	}
	for i, e := range b.Events {
		if e.ID == id {
			b.Events = append(b.Events[:i], b.Events[i+1:]...)
			break
		}
	}
	return nil
}

func (b *Book) hasEntries(eventID, lineID string) bool {
	for _, e := range b.Entries {
		if (eventID != "" && e.EventID == eventID) || (lineID != "" && e.LineID == lineID) {
			return true
		}
	}
	return false
}

// ---------- lines ----------

// CostBasis is what a line is expected to cost before any overrun: the
// contract once there is one, the estimate until then.
func (l Line) CostBasis() int64 {
	if l.NoCost {
		return 0
	}
	if l.Contracted {
		return l.ContractMinor
	}
	return l.EstimateMinor
}

// PutLine adds or updates a budget line and returns warnings about what the
// change leaves behind. now stamps the history.
func (b *Book) PutLine(in Line, now time.Time) (Line, []string, error) {
	in.Category = strings.TrimSpace(in.Category)
	in.Vendor = strings.TrimSpace(in.Vendor)
	ev, ok := b.Event(in.EventID)
	if !ok {
		return Line{}, nil, fmt.Errorf("no event %q", in.EventID)
	}
	if in.Category == "" {
		return Line{}, nil, errors.New("a budget line needs a category, such as Decor or Catering")
	}
	for _, v := range []int64{in.EstimateMinor, in.ContractMinor, in.ClientPriceMinor} {
		if v < 0 || v > MaxMinor {
			return Line{}, nil, errors.New("an amount on the line is out of range")
		}
	}
	if in.Installments == nil {
		in.Installments = []Installment{}
	}
	if in.NoCost {
		if in.Vendor != "" || in.Contracted || in.EstimateMinor != 0 || in.ContractMinor != 0 || len(in.Installments) > 0 {
			return Line{}, nil, errors.New("a no-cost line (your fee, a package price) has no vendor, no estimate, no contract and no installments")
		}
		if in.ClientPriceMinor == 0 {
			return Line{}, nil, errors.New("a no-cost line needs the price the client pays for it")
		}
	}
	if in.Contracted && in.Vendor == "" {
		return Line{}, nil, errors.New("a contracted line needs the vendor's name")
	}
	if !in.Contracted {
		in.ContractMinor = 0
	}
	var scheduled int64
	for i := range in.Installments {
		inst := &in.Installments[i]
		inst.Label = strings.TrimSpace(inst.Label)
		if inst.Label == "" {
			inst.Label = "Instalment " + strconv.Itoa(i+1)
		}
		if inst.Due.Zero() {
			return Line{}, nil, fmt.Errorf("%s has no due date", inst.Label)
		}
		if inst.AmountMinor <= 0 || inst.AmountMinor > MaxMinor {
			return Line{}, nil, fmt.Errorf("%s needs an amount above nought", inst.Label)
		}
		scheduled += inst.AmountMinor
	}
	if scheduled > in.CostBasis() {
		return Line{}, nil, fmt.Errorf("the instalments add up to %s, more than the line's %s of %s: fix one or the other",
			Format(ev.Currency, scheduled), basisWord(in), Format(ev.Currency, in.CostBasis()))
	}

	var warnings []string
	settled := b.settledOn(in.ID)
	if in.ID != "" && settled > in.CostBasis() && !in.NoCost {
		warnings = append(warnings, fmt.Sprintf("%s has already been paid (with tax withheld) against this line, more than its new %s of %s: the difference shows as an overpayment",
			Format(ev.Currency, settled), basisWord(in), Format(ev.Currency, in.CostBasis())))
	}
	if in.ID != "" && in.NoCost && settled > 0 {
		return Line{}, nil, errors.New("vendor payments are recorded against this line, so it cannot become a no-cost line")
	}

	if in.ID == "" {
		in.ID = b.nextID("L")
		in.History = []Change{{At: now, What: "added: " + describeLine(in, ev.Currency)}}
		b.Lines = append(b.Lines, in)
		return in, warnings, nil
	}
	for i, old := range b.Lines {
		if old.ID != in.ID {
			continue
		}
		if old.EventID != in.EventID {
			return Line{}, nil, errors.New("a line cannot be moved to another event: add it there and remove it here")
		}
		in.History = append(append([]Change{}, old.History...), diffLine(old, in, ev.Currency, now)...)
		b.Lines[i] = in
		return in, warnings, nil
	}
	return Line{}, nil, fmt.Errorf("no line %s", in.ID)
}

func basisWord(l Line) string {
	if l.Contracted {
		return "contract amount"
	}
	return "estimate"
}

func describeLine(l Line, c Currency) string {
	switch {
	case l.NoCost:
		return "no vendor cost, client price " + Format(c, l.ClientPriceMinor)
	case l.Contracted:
		return fmt.Sprintf("contracted %s with %s, client price %s", Format(c, l.ContractMinor), l.Vendor, Format(c, l.ClientPriceMinor))
	}
	return fmt.Sprintf("estimate %s, client price %s", Format(c, l.EstimateMinor), Format(c, l.ClientPriceMinor))
}

func diffLine(old, in Line, c Currency, now time.Time) []Change {
	var out []Change
	add := func(format string, args ...any) {
		out = append(out, Change{At: now, What: fmt.Sprintf(format, args...)})
	}
	if old.Category != in.Category {
		add("category %q → %q", old.Category, in.Category)
	}
	if old.Vendor != in.Vendor {
		add("vendor %q → %q", old.Vendor, in.Vendor)
	}
	if old.EstimateMinor != in.EstimateMinor {
		add("estimate %s → %s", Format(c, old.EstimateMinor), Format(c, in.EstimateMinor))
	}
	if old.Contracted != in.Contracted || old.ContractMinor != in.ContractMinor {
		was, became := "not contracted", "not contracted"
		if old.Contracted {
			was = Format(c, old.ContractMinor)
		}
		if in.Contracted {
			became = Format(c, in.ContractMinor)
		}
		add("contract %s → %s", was, became)
	}
	if old.ClientPriceMinor != in.ClientPriceMinor {
		add("client price %s → %s", Format(c, old.ClientPriceMinor), Format(c, in.ClientPriceMinor))
	}
	if old.NoCost != in.NoCost {
		add("no-cost line %t → %t", old.NoCost, in.NoCost)
	}
	if !sameInstallments(old.Installments, in.Installments) {
		add("instalments %s → %s", describeSchedule(old.Installments, c), describeSchedule(in.Installments, c))
	}
	return out
}

func sameInstallments(a, b []Installment) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func describeSchedule(list []Installment, c Currency) string {
	if len(list) == 0 {
		return "none"
	}
	var parts []string
	for _, i := range list {
		parts = append(parts, fmt.Sprintf("%s %s on %s", i.Label, Format(c, i.AmountMinor), i.Due))
	}
	return strings.Join(parts, "; ")
}

// RemoveLine deletes a line only if no money entry, live or voided, names it.
func (b *Book) RemoveLine(id string) error {
	if _, ok := b.Line(id); !ok {
		return fmt.Errorf("no line %s", id)
	}
	if b.hasEntries("", id) {
		return errors.New("money has been recorded against this line, so it stays: set it to what was actually agreed instead")
	}
	for i, l := range b.Lines {
		if l.ID == id {
			b.Lines = append(b.Lines[:i], b.Lines[i+1:]...)
			break
		}
	}
	return nil
}

// ---------- the money log ----------

// voided maps each voided entry id to the id of the void that cancelled it.
func (b *Book) voided() map[string]string {
	out := map[string]string{}
	for _, e := range b.Entries {
		if e.Kind == Void {
			out[e.Voids] = e.ID
		}
	}
	return out
}

// live is every entry that counts: not a void, not voided. Order in the log
// does not matter to anything built from it.
func (b *Book) live() []Entry {
	gone := b.voided()
	var out []Entry
	for _, e := range b.Entries {
		if e.Kind != Void && gone[e.ID] == "" {
			out = append(out, e)
		}
	}
	return out
}

func (b *Book) settledOn(lineID string) int64 {
	if lineID == "" {
		return 0
	}
	var total int64
	for _, e := range b.live() {
		if e.Kind == VendorPayment && e.LineID == lineID {
			total += e.AmountMinor + e.WithheldMinor
		}
	}
	return total
}

// Check validates an entry and returns the warnings a person should see
// before it is saved: a likely duplicate, an overpayment, a receipt larger
// than what was billed. An error means the entry cannot be recorded at all.
func (b *Book) Check(in Entry, today Date) (Entry, []string, error) {
	kind, err := ParseKind(string(in.Kind))
	if err != nil {
		return Entry{}, nil, err
	}
	in.Kind = kind
	in.Ref = strings.TrimSpace(in.Ref)
	ev, ok := b.Event(in.EventID)
	if !ok {
		return Entry{}, nil, fmt.Errorf("no event %q", in.EventID)
	}
	if in.Date.Zero() {
		return Entry{}, nil, errors.New("give the date the money moved or the bill went out")
	}
	if in.Date.After(today) {
		return Entry{}, nil, fmt.Errorf("%s is after today (%s): record money once it has moved, not before", in.Date, today)
	}
	if in.AmountMinor < 0 || in.WithheldMinor < 0 || in.AmountMinor > MaxMinor || in.WithheldMinor > MaxMinor {
		return Entry{}, nil, errors.New("an amount is out of range")
	}
	if in.AmountMinor+in.WithheldMinor == 0 {
		return Entry{}, nil, errors.New("the amount is nought")
	}
	if kind == ClientInvoice && in.WithheldMinor != 0 {
		return Entry{}, nil, errors.New("tax withheld belongs on the client's payment, not on the bill: record it when they pay")
	}
	if kind == ClientInvoice && in.AmountMinor == 0 {
		return Entry{}, nil, errors.New("the amount billed is nought")
	}
	var line Line
	if kind == VendorPayment {
		line, ok = b.Line(in.LineID)
		if !ok || line.EventID != ev.ID {
			return Entry{}, nil, errors.New("choose the budget line on this event that the payment is for")
		}
		if line.NoCost {
			return Entry{}, nil, errors.New("that is a no-cost line: there is no vendor to pay on it")
		}
	} else {
		in.LineID = ""
	}

	var warnings []string
	for _, e := range b.live() {
		if e.Kind == in.Kind && e.EventID == in.EventID && e.LineID == in.LineID && e.Date == in.Date &&
			e.AmountMinor == in.AmountMinor && e.WithheldMinor == in.WithheldMinor {
			warnings = append(warnings, fmt.Sprintf("this looks like a repeat of %s (%s, %s, %s): save it only if it really happened twice",
				e.ID, e.Kind.Label(), e.Date, Format(ev.Currency, e.AmountMinor)))
		}
	}
	gross := in.AmountMinor + in.WithheldMinor
	switch kind {
	case VendorPayment:
		after := b.settledOn(line.ID) + gross
		if after > line.CostBasis() {
			warnings = append(warnings, fmt.Sprintf("this takes %s on %s to %s, more than its %s of %s by %s: if it is an agreed extra, update the line first",
				line.Vendor+" "+line.Category, ev.Name, Format(ev.Currency, after), basisWord(line), Format(ev.Currency, line.CostBasis()), Format(ev.Currency, after-line.CostBasis())))
		}
		if !line.Contracted {
			warnings = append(warnings, "this line is still an estimate: a payment usually means a contract — mark the line contracted with the agreed amount")
		}
	case ClientReceipt:
		var billed, received int64
		for _, e := range b.live() {
			if e.EventID == ev.ID && e.Kind == ClientInvoice {
				billed += e.AmountMinor
			}
			if e.EventID == ev.ID && e.Kind == ClientReceipt {
				received += e.AmountMinor + e.WithheldMinor
			}
		}
		if received+gross > billed {
			warnings = append(warnings, fmt.Sprintf("the client will have paid %s against %s billed: if this is an advance, record the bill for it too, or the billing view will be short",
				Format(ev.Currency, received+gross), Format(ev.Currency, billed)))
		}
	}
	return in, warnings, nil
}

// Record appends an entry. If Check raised warnings, confirm must be true,
// so a duplicate or an overpayment is saved only on purpose.
func (b *Book) Record(in Entry, confirm bool, today Date, now time.Time) (Entry, []string, error) {
	checked, warnings, err := b.Check(in, today)
	if err != nil {
		return Entry{}, nil, err
	}
	if len(warnings) > 0 && !confirm {
		return Entry{}, warnings, ErrNeedsConfirm
	}
	checked.ID = b.nextID("M")
	checked.Voids, checked.Reason = "", ""
	checked.RecordedAt = now
	b.Entries = append(b.Entries, checked)
	return checked, warnings, nil
}

// ErrNeedsConfirm means the entry is valid but raised warnings nobody has
// accepted yet.
var ErrNeedsConfirm = errors.New("this needs a second look before it is saved")

// VoidEntry cancels an entry with a reason. The original stays in the log,
// marked void; the void itself is a new entry pointing at it.
func (b *Book) VoidEntry(id, reason string, today Date, now time.Time) (Entry, error) {
	reason = strings.TrimSpace(reason)
	target, ok := b.entry(id)
	if !ok {
		return Entry{}, fmt.Errorf("no entry %s", id)
	}
	if target.Kind == Void {
		return Entry{}, errors.New("a void cannot itself be voided: record the entry again instead")
	}
	if by := b.voided()[id]; by != "" {
		return Entry{}, fmt.Errorf("%s was already voided by %s", id, by)
	}
	if reason == "" {
		return Entry{}, errors.New("say why the entry is being voided")
	}
	v := Entry{ID: b.nextID("M"), Kind: Void, EventID: target.EventID, LineID: target.LineID, Date: today,
		Voids: id, Reason: reason, RecordedAt: now}
	b.Entries = append(b.Entries, v)
	return v, nil
}

// LogRow is an entry as the log view shows it.
type LogRow struct {
	Entry
	KindLabel string `json:"kindLabel"`
	Amount    Money  `json:"amount"`
	Withheld  Money  `json:"withheld"`
	Line      string `json:"line"`
	VoidedBy  string `json:"voidedBy"`
}

// Log lists an event's entries, newest recorded first, voids included.
func (b *Book) Log(eventID string) []LogRow {
	ev, _ := b.Event(eventID)
	gone := b.voided()
	out := []LogRow{}
	for _, e := range b.Entries {
		if e.EventID != eventID {
			continue
		}
		row := LogRow{Entry: e, KindLabel: e.Kind.Label(), Amount: Money{e.AmountMinor, ev.Currency},
			Withheld: Money{e.WithheldMinor, ev.Currency}, VoidedBy: gone[e.ID]}
		if l, ok := b.Line(e.LineID); ok {
			row.Line = strings.TrimSpace(l.Category + " · " + l.Vendor)
		}
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].RecordedAt.After(out[j].RecordedAt) })
	return out
}

// NameKey is how two names are compared: case, spaces and punctuation removed,
// so "Sharma Caterers", "sharma caterers" and "Sharma-Caterers." are one.
func NameKey(s string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}
