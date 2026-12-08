package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/daily-cash-up-z-report-book/internal/cashup"
)

var clock = func() time.Time { return time.Date(2026, 12, 3, 22, 0, 0, 0, time.UTC) }

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "book.json")
	store, err := OpenStore(path, cashup.India)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>t</title>")}}
	return NewServer(store, ui, clock), path
}

func do(t *testing.T, srv http.Handler, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, reader)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return out
}

// day is a JSON close exactly as the interface sends it: amounts as strings.
func day(date string) map[string]any {
	return map[string]any{
		"date": date, "cashier": "Asha", "manager": "Ravi",
		"grossSales": "1000.00", "discounts": "0",
		"taxes":        []map[string]any{{"class": "gst5", "taxable": "952.38", "tax": "47.62"}},
		"tenders":      []map[string]any{{"tender": "cash", "pos": "600"}, {"tender": "upi", "pos": "400"}},
		"openingFloat": "2000", "counted": true, "floatKept": "2000",
		"count": []map[string]any{{"value": "500", "count": 5}, {"value": "100", "count": 1}},
	}
}

func TestCloseLifecycle(t *testing.T) {
	srv, path := newTestServer(t)

	// An unsaved day comes back as a carried-forward draft.
	rec := do(t, srv, "GET", "/api/close?date=2026-12-01", nil)
	got := decode[closeResponse](t, rec)
	if rec.Code != 200 || got.Stored || got.Close.OpeningFloat != 200000 || len(got.Close.Tenders) != 6 {
		t.Fatalf("draft %d %+v", rec.Code, got)
	}

	rec = do(t, srv, "PUT", "/api/close", day("2026-12-01"))
	got = decode[closeResponse](t, rec)
	if rec.Code != 200 || !got.Stored || got.Recon.ExpectedCash != 260000 || got.Recon.CashState != cashup.CashBalanced {
		t.Fatalf("put %d %s", rec.Code, rec.Body)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("data file %v %v", info, err)
	}

	rec = do(t, srv, "POST", "/api/finalise?date=2026-12-01&by=Ravi", nil)
	if got = decode[closeResponse](t, rec); rec.Code != 200 || got.Close.Status != cashup.StatusFinal {
		t.Fatalf("finalise %d %s", rec.Code, rec.Body)
	}
	if rec = do(t, srv, "PUT", "/api/close", day("2026-12-01")); rec.Code != http.StatusConflict {
		t.Fatalf("overwrite final: %d", rec.Code)
	}

	// Settlement arrives next day on a finalised close.
	rec = do(t, srv, "PUT", "/api/statement", map[string]any{"date": "2026-12-01", "tender": "upi", "statement": "398.00", "note": "MDR"})
	got = decode[closeResponse](t, rec)
	if rec.Code != 200 || got.Recon.Tenders[1].State != cashup.TenderMismatch || got.Recon.Tenders[1].Diff != -200 {
		t.Fatalf("statement %d %s", rec.Code, rec.Body)
	}

	// The next day's draft carries forward.
	got = decode[closeResponse](t, do(t, srv, "GET", "/api/close?date=2026-12-02", nil))
	if got.Previous != "2026-12-01" || got.Close.OpeningFloat != 200000 || got.Close.Cashier != "Asha" {
		t.Fatalf("carry %+v", got.Close)
	}

	rec = do(t, srv, "GET", "/api/zreport.txt?date=2026-12-01", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "DAILY Z-REPORT  2026-12-01  [FINAL]") {
		t.Fatalf("z text %d %s", rec.Code, rec.Body)
	}
	if rec = do(t, srv, "GET", "/api/zreport?date=2026-11-01", nil); rec.Code != 404 {
		t.Fatalf("missing z %d", rec.Code)
	}

	rec = do(t, srv, "GET", "/api/month.csv?month=2026-12", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "TOTAL,,,,1000.00") || rec.Header().Get("Content-Type") != "text/csv; charset=utf-8" {
		t.Fatalf("csv %d %s", rec.Code, rec.Body)
	}
	mb := decode[cashup.MonthBook](t, do(t, srv, "GET", "/api/month", nil))
	if mb.Month != "2026-12" || len(mb.Rows) != 1 || strings.Join(mb.MissingDays, ",") != "2026-12-02,2026-12-03" {
		t.Fatalf("month %+v", mb)
	}

	log := decode[cashup.VarianceLog](t, do(t, srv, "GET", "/api/variances?from=2026-12-01&to=2026-12-31", nil))
	if len(log.Entries) != 1 || log.NetTenders != -200 {
		t.Fatalf("variances %+v", log)
	}

	if rec = do(t, srv, "POST", "/api/reopen", map[string]string{"date": "2026-12-01"}); rec.Code != 400 {
		t.Fatalf("reopen without reason %d", rec.Code)
	}
	if rec = do(t, srv, "POST", "/api/reopen", map[string]string{"date": "2026-12-01", "reason": "recount"}); rec.Code != 200 {
		t.Fatalf("reopen %d %s", rec.Code, rec.Body)
	}
	if rec = do(t, srv, "DELETE", "/api/close?date=2026-12-01", nil); rec.Code != 200 {
		t.Fatalf("delete %d", rec.Code)
	}

	// Reload from disk: the file is the whole state.
	store, err := OpenStore(path, cashup.Philippines)
	if err != nil {
		t.Fatal(err)
	}
	store.Read(func(b *cashup.Book) {
		if b.Settings.Market != cashup.India || len(b.Closes) != 0 {
			t.Fatalf("reloaded %+v", b)
		}
	})
}

func TestFinaliseRefusedUntilCounted(t *testing.T) {
	srv, _ := newTestServer(t)
	body := day("2026-12-01")
	body["counted"] = false
	do(t, srv, "PUT", "/api/close", body)
	rec := do(t, srv, "POST", "/api/finalise?date=2026-12-01", nil)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "not been counted") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestBadInputs(t *testing.T) {
	srv, _ := newTestServer(t)
	bad := day("2026-12-01")
	bad["grossSales"] = "1.234"
	cases := []struct {
		method, target string
		body           any
		want           int
	}{
		{"PUT", "/api/close", bad, 400},
		{"PUT", "/api/close", map[string]any{"date": "2026-12-01", "bogus": 1}, 400},
		{"GET", "/api/close?date=yesterday", nil, 400},
		{"GET", "/api/month?month=2026-13", nil, 400},
		{"GET", "/api/variances?threshold=0", nil, 400},
		{"GET", "/api/defaults?market=US", nil, 400},
		{"PUT", "/api/settings", map[string]any{"market": "US"}, 400},
		{"POST", "/api/finalise?date=2026-12-01", nil, 400},
	}
	for _, c := range cases {
		if rec := do(t, srv, c.method, c.target, c.body); rec.Code != c.want {
			t.Errorf("%s %s = %d %s, want %d", c.method, c.target, rec.Code, rec.Body, c.want)
		}
	}
}

func TestCrossOriginWriteRefused(t *testing.T) {
	srv, _ := newTestServer(t)
	raw, _ := json.Marshal(day("2026-12-01"))
	req := httptest.NewRequest("PUT", "http://127.0.0.1:8080/api/close", bytes.NewReader(raw))
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin write %d", rec.Code)
	}
	req = httptest.NewRequest("PUT", "http://127.0.0.1:8080/api/close", bytes.NewReader(raw))
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("same-origin write %d %s", rec.Code, rec.Body)
	}
}

func TestSettingsAndDefaults(t *testing.T) {
	srv, _ := newTestServer(t)
	ph := decode[cashup.Settings](t, do(t, srv, "GET", "/api/defaults?market=ph", nil))
	ph.Business = "Kape ni Lola"
	rec := do(t, srv, "PUT", "/api/settings", ph)
	st := decode[stateResponse](t, rec)
	if rec.Code != 200 || st.Currency != "₱" || st.Settings.Business != "Kape ni Lola" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec = do(t, srv, "GET", "/", nil); rec.Code != 200 || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("ui %d", rec.Code)
	}
}

func TestStoreRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(path, cashup.India); err == nil {
		t.Fatal("corrupt file opened")
	}
}
