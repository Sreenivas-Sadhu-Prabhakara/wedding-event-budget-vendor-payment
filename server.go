package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/wedding-event-budget-vendor-payment/internal/budget"
)

const maxBodyBytes = 1 << 20

// Server wires the embedded interface and the JSON API over one Store. All
// amounts arrive as the text the planner typed and are parsed here, in Go, by
// the one tested parser; the browser does no money arithmetic.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	now   func() time.Time
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), now: time.Now}
	s.mux.Handle("GET /", http.FileServerFS(ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/event", s.handleEvent)
	s.mux.HandleFunc("GET /api/calendar", s.handleCalendar)
	s.mux.HandleFunc("GET /api/calendar.csv", s.handleCalendarCSV)
	s.mux.HandleFunc("GET /api/portfolio", s.handlePortfolio)
	s.mux.HandleFunc("PUT /api/event", s.handlePutEvent)
	s.mux.HandleFunc("DELETE /api/event", s.handleDeleteEvent)
	s.mux.HandleFunc("PUT /api/line", s.handlePutLine)
	s.mux.HandleFunc("DELETE /api/line", s.handleDeleteLine)
	s.mux.HandleFunc("POST /api/entry", s.handleEntry)
	s.mux.HandleFunc("POST /api/void", s.handleVoid)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	// Only a loopback name may reach the book: a site that rebinds its own
	// domain to 127.0.0.1 sends a matching Host and Origin, which the Origin
	// check alone lets through to read and write it.
	host := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		host = h
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" && host != "[::1]" {
		writeError(w, http.StatusForbidden, errors.New("this tool answers only on its loopback address"))
		return
	}
	// A page on another site must not be able to post payments into this book.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			writeError(w, http.StatusForbidden, errors.New("requests from another site are refused"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) today() budget.Date {
	t := s.now()
	return budget.NewDate(t.Year(), t.Month(), t.Day())
}

// ---------- reads ----------

type stateResponse struct {
	Today    budget.Date    `json:"today"`
	DataFile string         `json:"dataFile"`
	Events   []budget.Event `json:"events"`
	Horizon  int            `json:"defaultHorizon"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{Today: s.today(), DataFile: s.store.Path(), Events: []budget.Event{}, Horizon: budget.DefaultHorizon}
	s.store.Read(func(b *budget.Book) { out.Events = append(out.Events, b.Events...) })
	writeJSON(w, http.StatusOK, out)
}

type eventResponse struct {
	View budget.EventView `json:"view"`
	Log  []budget.LogRow  `json:"log"`
}

func (s *Server) handleEvent(w http.ResponseWriter, r *http.Request) {
	asOf, horizon, err := s.window(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	id := r.URL.Query().Get("id")
	var out eventResponse
	s.store.Read(func(b *budget.Book) {
		out.View, err = b.EventView(id, asOf, horizon)
		out.Log = b.Log(id)
	})
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) calendar(r *http.Request) (budget.Calendar, error) {
	asOf, horizon, err := s.window(r)
	if err != nil {
		return budget.Calendar{}, err
	}
	var cal budget.Calendar
	s.store.Read(func(b *budget.Book) { cal, err = b.Calendar(asOf, horizon) })
	return cal, err
}

func (s *Server) handleCalendar(w http.ResponseWriter, r *http.Request) {
	cal, err := s.calendar(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, cal)
}

func (s *Server) handleCalendarCSV(w http.ResponseWriter, r *http.Request) {
	cal, err := s.calendar(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="payment-calendar-%s.csv"`, cal.AsOf))
	_ = budget.WriteCalendarCSV(w, cal)
}

func (s *Server) handlePortfolio(w http.ResponseWriter, r *http.Request) {
	asOf, horizon, err := s.window(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var out budget.Portfolio
	s.store.Read(func(b *budget.Book) { out, err = b.Portfolio(asOf, horizon) })
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// window reads asOf (blank = today, read now) and horizon (blank = default).
func (s *Server) window(r *http.Request) (budget.Date, int, error) {
	q := r.URL.Query()
	asOf, err := budget.ParseDate(q.Get("asOf"))
	if err != nil {
		return budget.Date{}, 0, err
	}
	if asOf.Zero() {
		asOf = s.today()
	}
	horizon := budget.DefaultHorizon
	if raw := strings.TrimSpace(q.Get("horizon")); raw != "" {
		horizon, err = strconv.Atoi(raw)
		if err != nil || horizon < 0 || horizon > budget.MaxHorizon {
			return budget.Date{}, 0, fmt.Errorf("%q is not a window of 0 to %d days", raw, budget.MaxHorizon)
		}
	}
	return asOf, horizon, nil
}

// ---------- writes ----------

type eventRequest struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Client   string `json:"client"`
	Date     string `json:"date"`
	Currency string `json:"currency"`
	TaxBasis string `json:"taxBasis"`
	Closed   bool   `json:"closed"`
}

func (s *Server) handlePutEvent(w http.ResponseWriter, r *http.Request) {
	var in eventRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	date, err := budget.ParseDate(in.Date)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved budget.Event
	err = s.store.Write(func(b *budget.Book) error {
		saved, err = b.PutEvent(budget.Event{ID: in.ID, Name: in.Name, Client: in.Client, Date: date,
			Currency: budget.Currency(in.Currency), TaxBasis: budget.TaxBasis(in.TaxBasis), Closed: in.Closed})
		return err
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteEvent(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if err := s.store.Write(func(b *budget.Book) error { return b.RemoveEvent(id) }); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": id})
}

type installmentRequest struct {
	Label  string `json:"label"`
	Due    string `json:"due"`
	Amount string `json:"amount"`
}

type lineRequest struct {
	ID           string               `json:"id"`
	EventID      string               `json:"eventId"`
	Category     string               `json:"category"`
	Vendor       string               `json:"vendor"`
	NoCost       bool                 `json:"noCost"`
	Estimate     string               `json:"estimate"`
	Contracted   bool                 `json:"contracted"`
	Contract     string               `json:"contract"`
	ClientPrice  string               `json:"clientPrice"`
	Installments []installmentRequest `json:"installments"`
}

func amountField(name, raw string, optional bool) (int64, error) {
	var v int64
	var err error
	if optional {
		v, err = budget.ParseOptionalAmount(raw)
	} else {
		v, err = budget.ParseAmount(raw)
	}
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	return v, nil
}

func (in lineRequest) parse() (budget.Line, error) {
	l := budget.Line{ID: in.ID, EventID: in.EventID, Category: in.Category, Vendor: in.Vendor, NoCost: in.NoCost, Contracted: in.Contracted}
	var err error
	if l.EstimateMinor, err = amountField("Estimate", in.Estimate, true); err != nil {
		return l, err
	}
	if in.Contracted {
		if l.ContractMinor, err = amountField("Contract amount", in.Contract, false); err != nil {
			return l, err
		}
	}
	if l.ClientPriceMinor, err = amountField("Client price", in.ClientPrice, true); err != nil {
		return l, err
	}
	for i, inst := range in.Installments {
		if strings.TrimSpace(inst.Due) == "" && strings.TrimSpace(inst.Amount) == "" && strings.TrimSpace(inst.Label) == "" {
			continue // an empty row the form left
		}
		due, err := budget.ParseDate(inst.Due)
		if err != nil {
			return l, fmt.Errorf("instalment %d: %w", i+1, err)
		}
		amount, err := amountField(fmt.Sprintf("Instalment %d", i+1), inst.Amount, false)
		if err != nil {
			return l, err
		}
		l.Installments = append(l.Installments, budget.Installment{Label: inst.Label, Due: due, AmountMinor: amount})
	}
	return l, nil
}

type lineResponse struct {
	Line     budget.Line `json:"line"`
	Warnings []string    `json:"warnings"`
}

func (s *Server) handlePutLine(w http.ResponseWriter, r *http.Request) {
	var in lineRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	line, err := in.parse()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := lineResponse{Warnings: []string{}}
	err = s.store.Write(func(b *budget.Book) error {
		var warnings []string
		out.Line, warnings, err = b.PutLine(line, s.now())
		out.Warnings = append(out.Warnings, warnings...)
		return err
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteLine(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if err := s.store.Write(func(b *budget.Book) error { return b.RemoveLine(id) }); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": id})
}

type entryRequest struct {
	Kind     string `json:"kind"`
	EventID  string `json:"eventId"`
	LineID   string `json:"lineId"`
	Date     string `json:"date"`
	Amount   string `json:"amount"`
	Withheld string `json:"withheld"`
	Ref      string `json:"ref"`
	Confirm  bool   `json:"confirm"`
}

type entryResponse struct {
	Entry        *budget.Entry `json:"entry,omitempty"`
	Warnings     []string      `json:"warnings"`
	NeedsConfirm bool          `json:"needsConfirm"`
	Error        string        `json:"error,omitempty"`
}

func (s *Server) handleEntry(w http.ResponseWriter, r *http.Request) {
	var in entryRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	kind, err := budget.ParseKind(in.Kind)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	date, err := budget.ParseDate(in.Date)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	amount, err := amountField("Amount", in.Amount, kind == budget.ClientReceipt || kind == budget.VendorPayment)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	withheld, err := amountField("Tax withheld", in.Withheld, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	entry := budget.Entry{Kind: kind, EventID: in.EventID, LineID: in.LineID, Date: date, AmountMinor: amount, WithheldMinor: withheld, Ref: in.Ref}
	out := entryResponse{Warnings: []string{}}
	err = s.store.Write(func(b *budget.Book) error {
		saved, warnings, err := b.Record(entry, in.Confirm, s.today(), s.now())
		out.Warnings = append(out.Warnings, warnings...)
		if err == nil {
			out.Entry = &saved
		}
		return err
	})
	switch {
	case errors.Is(err, budget.ErrNeedsConfirm):
		out.NeedsConfirm, out.Error = true, err.Error()
		writeJSON(w, http.StatusConflict, out)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

type voidRequest struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

func (s *Server) handleVoid(w http.ResponseWriter, r *http.Request) {
	var in voidRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved budget.Entry
	err := s.store.Write(func(b *budget.Book) error {
		var err error
		saved, err = b.VoidEntry(in.ID, in.Reason, s.today(), s.now())
		return err
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
