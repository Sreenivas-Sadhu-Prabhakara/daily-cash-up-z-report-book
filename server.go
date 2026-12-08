package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/daily-cash-up-z-report-book/internal/cashup"
)

// maxBodyBytes caps every request body. A day's close is a few kilobytes.
const maxBodyBytes = 1 << 20

// Server wires the local web interface and the JSON API over one Store.
// Everything is same-origin and nothing leaves the machine.
type Server struct {
	store *Store
	ui    fs.FS
	now   func() time.Time
	mux   *http.ServeMux
}

// NewServer builds the router. now is the clock, swapped in tests.
func NewServer(store *Store, ui fs.FS, now func() time.Time) *Server {
	s := &Server{store: store, ui: ui, now: now, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	// A write must come from this page. A browser adds Origin to cross-site
	// requests, so a page in another tab cannot post into the book.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			writeError(w, http.StatusForbidden, errors.New("cross-origin request refused"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/defaults", s.handleDefaults)
	s.mux.HandleFunc("GET /api/close", s.handleGetClose)
	s.mux.HandleFunc("GET /api/zreport", s.handleZReport)
	s.mux.HandleFunc("GET /api/zreport.txt", s.handleZReportText)
	s.mux.HandleFunc("GET /api/month", s.handleMonth)
	s.mux.HandleFunc("GET /api/month.csv", s.handleMonthCSV)
	s.mux.HandleFunc("GET /api/variances", s.handleVariances)

	s.mux.HandleFunc("PUT /api/close", s.handlePutClose)
	s.mux.HandleFunc("DELETE /api/close", s.handleDeleteClose)
	s.mux.HandleFunc("POST /api/finalise", s.handleFinalise)
	s.mux.HandleFunc("POST /api/reopen", s.handleReopen)
	s.mux.HandleFunc("PUT /api/statement", s.handleStatement)
	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
}

func (s *Server) today() string { return s.now().Format("2006-01-02") }
func (s *Server) stamp() string { return s.now().Format(time.RFC3339) }

// ---------- reads ----------

type daySummary struct {
	Date      string       `json:"date"`
	Status    string       `json:"status"`
	Cashier   string       `json:"cashier"`
	NetSales  cashup.Money `json:"netSales"`
	Variance  cashup.Money `json:"variance"`
	CashState string       `json:"cashState"`
	Errors    int          `json:"errors"`
	Warnings  int          `json:"warnings"`
}

type stateResponse struct {
	Today    string          `json:"today"`
	DataFile string          `json:"dataFile"`
	Settings cashup.Settings `json:"settings"`
	Currency string          `json:"currency"`
	Days     []daySummary    `json:"days"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{Today: s.today(), DataFile: s.store.Path(), Days: []daySummary{}}
	s.store.Read(func(b *cashup.Book) {
		out.Settings = b.Settings
		out.Currency = b.Settings.Currency()
		for i := len(b.Closes) - 1; i >= 0; i-- {
			c, rec, _ := b.Recon(b.Closes[i].Date)
			d := daySummary{Date: c.Date, Status: c.Status, Cashier: c.Cashier, NetSales: rec.NetSales, Variance: rec.Variance, CashState: rec.CashState}
			for _, ch := range rec.Checks {
				switch ch.Level {
				case cashup.LevelError:
					d.Errors++
				case cashup.LevelWarn:
					d.Warnings++
				}
			}
			out.Days = append(out.Days, d)
		}
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDefaults(w http.ResponseWriter, r *http.Request) {
	m := cashup.Market(strings.ToUpper(r.URL.Query().Get("market")))
	if m != cashup.India && m != cashup.Philippines {
		writeError(w, http.StatusBadRequest, errors.New("market must be IN or PH"))
		return
	}
	writeJSON(w, http.StatusOK, cashup.DefaultSettings(m))
}

type closeResponse struct {
	Stored   bool         `json:"stored"`
	Previous string       `json:"previous"`
	Close    cashup.Close `json:"close"`
	Recon    cashup.Recon `json:"recon"`
}

// closeView is a stored day with its reconciliation, or a carried-forward
// draft that has not been saved yet.
func (s *Server) closeView(date string) (closeResponse, error) {
	if _, err := cashup.ParseDay(date); err != nil {
		return closeResponse{}, err
	}
	var out closeResponse
	var err error
	s.store.Read(func(b *cashup.Book) {
		prev := b.Previous(date)
		if prev != nil {
			out.Previous = prev.Date
		}
		if c, rec, ok := b.Recon(date); ok {
			out.Stored, out.Close, out.Recon = true, c, rec
			return
		}
		out.Close, err = b.Draft(date)
		if err == nil {
			out.Recon = cashup.Reconcile(b.Settings, &out.Close, prev)
		}
	})
	return out, err
}

func (s *Server) handleGetClose(w http.ResponseWriter, r *http.Request) {
	out, err := s.closeView(dateParam(r, s.today()))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleZReport(w http.ResponseWriter, r *http.Request) {
	z, ok := s.zreport(r)
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("no close is saved for that day"))
		return
	}
	writeJSON(w, http.StatusOK, z)
}

func (s *Server) handleZReportText(w http.ResponseWriter, r *http.Request) {
	z, ok := s.zreport(r)
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("no close is saved for that day"))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="z-report-%s.txt"`, z.Close.Date))
	_, _ = io.WriteString(w, z.Text())
}

func (s *Server) zreport(r *http.Request) (cashup.ZReport, bool) {
	date := dateParam(r, s.today())
	var z cashup.ZReport
	var ok bool
	s.store.Read(func(b *cashup.Book) { z, ok = b.ZReportFor(date) })
	return z, ok
}

func (s *Server) month(r *http.Request) (cashup.MonthBook, error) {
	month := strings.TrimSpace(r.URL.Query().Get("month"))
	if month == "" {
		month = s.today()[:7]
	}
	var mb cashup.MonthBook
	var err error
	s.store.Read(func(b *cashup.Book) { mb, err = b.Month(month, s.now()) })
	return mb, err
}

func (s *Server) handleMonth(w http.ResponseWriter, r *http.Request) {
	mb, err := s.month(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, mb)
}

func (s *Server) handleMonthCSV(w http.ResponseWriter, r *http.Request) {
	mb, err := s.month(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var buf bytes.Buffer
	if err := mb.WriteCSV(&buf); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="sales-book-%s.csv"`, mb.Month))
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) handleVariances(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	to := strings.TrimSpace(q.Get("to"))
	if to == "" {
		to = s.today()
	}
	from := strings.TrimSpace(q.Get("from"))
	if from == "" {
		from = s.now().AddDate(0, 0, -30).Format("2006-01-02")
	}
	threshold := 3
	if raw := strings.TrimSpace(q.Get("threshold")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 366 {
			writeError(w, http.StatusBadRequest, fmt.Errorf("threshold %q must be a whole number from 1 to 366", raw))
			return
		}
		threshold = n
	}
	var log cashup.VarianceLog
	var err error
	s.store.Read(func(b *cashup.Book) { log, err = b.Variances(from, to, threshold) })
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, log)
}

// ---------- writes ----------

func (s *Server) handlePutClose(w http.ResponseWriter, r *http.Request) {
	var c cashup.Close
	if err := decodeBody(r, &c); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *cashup.Book) error {
		_, err := b.Put(c, s.stamp())
		return err
	}); err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	s.respondClose(w, c.Date)
}

func (s *Server) handleDeleteClose(w http.ResponseWriter, r *http.Request) {
	date := dateParam(r, "")
	if err := s.store.Write(func(b *cashup.Book) error { return b.Delete(date) }); err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	s.respondClose(w, date)
}

func (s *Server) handleFinalise(w http.ResponseWriter, r *http.Request) {
	date := dateParam(r, "")
	by := r.URL.Query().Get("by")
	if err := s.store.Write(func(b *cashup.Book) error {
		_, err := b.Finalise(date, by, s.stamp())
		return err
	}); err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	s.respondClose(w, date)
}

func (s *Server) handleReopen(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Date   string `json:"date"`
		Reason string `json:"reason"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *cashup.Book) error { return b.Reopen(in.Date, in.Reason, s.stamp()) }); err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	s.respondClose(w, in.Date)
}

func (s *Server) handleStatement(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Date      string        `json:"date"`
		Tender    string        `json:"tender"`
		Statement *cashup.Money `json:"statement"`
		Note      string        `json:"note"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *cashup.Book) error {
		return b.SetStatement(in.Date, strings.ToLower(strings.TrimSpace(in.Tender)), in.Statement, in.Note, s.stamp())
	}); err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	s.respondClose(w, in.Date)
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in cashup.Settings
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(b *cashup.Book) error { return b.SetSettings(in) }); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) respondClose(w http.ResponseWriter, date string) {
	out, err := s.closeView(date)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------- plumbing ----------

func statusFor(err error) int {
	if errors.Is(err, cashup.ErrFinal) {
		return http.StatusConflict
	}
	if strings.HasPrefix(err.Error(), "could not") {
		return http.StatusInternalServerError
	}
	return http.StatusBadRequest
}

func dateParam(r *http.Request, fallback string) string {
	if d := strings.TrimSpace(r.URL.Query().Get("date")); d != "" {
		return d
	}
	return fallback
}

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("the request was not understood: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
