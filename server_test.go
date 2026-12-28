package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/wedding-event-budget-vendor-payment/internal/budget"
)

func testServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "book.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ui, _ := fs.Sub(webFiles, "web")
	s := NewServer(store, ui)
	s.now = func() time.Time { return time.Date(2027, 2, 1, 9, 0, 0, 0, time.Local) }
	return s, path
}

func call(t *testing.T, s *Server, method, url, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, "http://127.0.0.1:20739"+url, strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestRecordingFlowThroughTheAPI(t *testing.T) {
	s, path := testServer(t)
	code, ev := call(t, s, "PUT", "/api/event", `{"name":"Santos–Reyes wedding","currency":"PHP","taxBasis":"incl","date":"2027-04-10"}`)
	if code != 200 {
		t.Fatalf("event: %d %v", code, ev)
	}
	id := ev["id"].(string)
	code, line := call(t, s, "PUT", "/api/line", `{"eventId":"`+id+`","category":"Catering","vendor":"Kusina ni Lola","contracted":true,
		"contract":"250,000","clientPrice":"300,000","installments":[{"label":"Downpayment","due":"2027-01-15","amount":"125,000"},{"label":"","due":"","amount":""}]}`)
	if code != 200 {
		t.Fatalf("line: %d %v", code, line)
	}
	lineID := line["line"].(map[string]any)["id"].(string)

	// A decimal comma is refused, not read as eight thousand.
	code, out := call(t, s, "POST", "/api/entry", `{"kind":"vendor_payment","eventId":"`+id+`","lineId":"`+lineID+`","date":"2027-01-15","amount":"80,50"}`)
	if code != 400 || !strings.Contains(out["error"].(string), "80,50") {
		t.Fatalf("decimal comma: %d %v", code, out)
	}
	body := `{"kind":"vendor_payment","eventId":"` + id + `","lineId":"` + lineID + `","date":"2027-01-15","amount":"122,500","withheld":"2,500"}`
	if code, out = call(t, s, "POST", "/api/entry", body); code != 200 {
		t.Fatalf("payment: %d %v", code, out)
	}
	// The same payment again is held for confirmation and not saved.
	if code, out = call(t, s, "POST", "/api/entry", body); code != 409 || out["needsConfirm"] != true {
		t.Fatalf("repeat: %d %v", code, out)
	}
	// An unknown kind label is refused.
	if code, _ = call(t, s, "POST", "/api/entry", `{"kind":"Paid to vendor","eventId":"`+id+`","date":"2027-01-15","amount":"1"}`); code != 400 {
		t.Fatalf("label as kind: %d", code)
	}

	code, cal := call(t, s, "GET", "/api/calendar?horizon=30", "")
	if code != 200 {
		t.Fatal(code)
	}
	noDate := cal["noDate"].([]any)
	if len(noDate) != 1 || noDate[0].(map[string]any)["open"].(map[string]any)["text"] != "₱125,000.00" {
		t.Fatalf("the unscheduled balance must be on the calendar: %v", noDate)
	}
	if len(cal["overdue"].([]any)) != 0 {
		t.Fatalf("the downpayment was settled net of tax withheld: %v", cal["overdue"])
	}

	// Restart: the payment is still there, once.
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	var entries int
	store.Read(func(b *budget.Book) { entries = len(b.Entries) })
	if entries != 1 {
		t.Fatalf("after restart: %d entries, want 1", entries)
	}

	req := httptest.NewRequest("GET", "http://127.0.0.1:20739/api/calendar.csv", nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "no due date,,,Santos–Reyes wedding,no,Catering,Kusina ni Lola,No due date set,PHP,125000.00,yes") {
		t.Fatalf("csv:\n%s", rec.Body.String())
	}
}

func TestCrossSiteWritesAreRefused(t *testing.T) {
	s, _ := testServer(t)
	req := httptest.NewRequest("PUT", "http://127.0.0.1:20739/api/event", strings.NewReader(`{"name":"x","currency":"INR","taxBasis":"incl"}`))
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site write answered %d", rec.Code)
	}
}

// Review: a site that rebinds its domain to 127.0.0.1 sends a Host and an
// Origin that match each other, so the Origin check alone let it read the
// whole book and post a bill into it.
func TestRebindingHostIsRefused(t *testing.T) {
	s, _ := testServer(t)
	for _, tc := range []struct{ method, url, body string }{
		{"GET", "http://evil.example:20739/api/portfolio", ""},
		{"PUT", "http://evil.example:20739/api/event", `{"name":"x","currency":"INR","taxBasis":"incl"}`},
	} {
		req := httptest.NewRequest(tc.method, tc.url, strings.NewReader(tc.body))
		req.Header.Set("Origin", "http://evil.example:20739")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s answered %d", tc.method, tc.url, rec.Code)
		}
	}
	for _, host := range []string{"127.0.0.1:20739", "localhost:20739", "[::1]:20739"} {
		req := httptest.NewRequest("GET", "http://"+host+"/api/state", nil)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("loopback %s answered %d", host, rec.Code)
		}
	}
}

func TestBadWindowIsRefused(t *testing.T) {
	s, _ := testServer(t)
	for _, url := range []string{"/api/calendar?horizon=abc", "/api/calendar?horizon=999", "/api/portfolio?asOf=2027-02-30"} {
		if code, _ := call(t, s, "GET", url, ""); code != 400 {
			t.Errorf("%s answered %d", url, code)
		}
	}
}

func TestDamagedDataFileIsRefused(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"empty.json": "", "cut.json": `{"events":[{"id":"E1","name":"We`,
		"null.json": "null", "object.json": "{}", "nolists.json": `{"events":null,"lines":null,"entries":null,"seq":3}`} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err == nil {
			t.Errorf("%s opened as a new, empty book", name)
		}
	}
}

func TestFailedWriteChangesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := OpenStore(filepath.Join(dir, "book.json"))
	if err != nil {
		t.Fatal(err)
	}
	count := func() (n int) { s.Read(func(b *budget.Book) { n = len(b.Events) }); return }
	add := func(fail error) error {
		return s.Write(func(b *budget.Book) error {
			_, err := b.PutEvent(budget.Event{Name: "E", Currency: budget.INR, TaxBasis: budget.TaxIncluded})
			if err != nil {
				return err
			}
			return fail
		})
	}
	if err := add(nil); err != nil {
		t.Fatal(err)
	}
	if err := add(errors.New("no")); err == nil || count() != 1 {
		t.Fatalf("a rejected edit stayed in memory: %d events", count())
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // the folder is now a file, so every save fails
		t.Fatal(err)
	}
	if err := add(nil); err == nil || count() != 1 {
		t.Fatalf("a failed save stayed in memory: %d events", count())
	}
}
