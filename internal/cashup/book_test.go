package cashup

import (
	"bytes"
	"encoding/csv"
	"errors"
	"strings"
	"testing"
	"time"
)

const at = "2026-12-02T23:00:00+05:30"

func putFinal(t *testing.T, b *Book, c Close) {
	t.Helper()
	if _, err := b.Put(c, at); err != nil {
		t.Fatalf("put %s: %v", c.Date, err)
	}
	if _, err := b.Finalise(c.Date, "Ravi", at); err != nil {
		t.Fatalf("finalise %s: %v", c.Date, err)
	}
}

func TestDraftCarriesForward(t *testing.T) {
	b := NewBook(India)
	c := cafeDay(t, b, "2026-12-01")
	c.ZNumber, c.FirstInvoice, c.LastInvoice = 10, 100, 180
	c.ClosingGrandTotal = 1050000
	c.Count[0].Count = 7 // ₹500 over the cafeDay count, kept as extra float
	c.FloatKept = 250000
	c.VarianceNote = "extra 500 found under tray"
	putFinal(t, b, c)

	d, err := b.Draft("2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if d.OpeningFloat != 250000 || d.ZNumber != 11 || d.FirstInvoice != 181 || d.OpeningGrandTotal != 1050000 || d.Cashier != "Asha" {
		t.Fatalf("draft not carried forward: %+v", d)
	}
	if len(d.Tenders) != len(b.Settings.Tenders) || len(d.Taxes) != len(b.Settings.TaxClasses) || len(d.Count) != len(b.Settings.Denominations) {
		t.Fatalf("draft lines missing: %d tenders %d taxes %d denoms", len(d.Tenders), len(d.Taxes), len(d.Count))
	}
	if _, err := b.Draft("12/02/2026"); err == nil {
		t.Fatal("bad date accepted")
	}
}

func TestFinaliseLocksAndReopenLogs(t *testing.T) {
	b := NewBook(India)
	c := cafeDay(t, b, "2026-12-01")
	putFinal(t, b, c)
	if _, err := b.Put(c, at); !errors.Is(err, ErrFinal) {
		t.Fatalf("overwrite of final day: %v", err)
	}
	if err := b.Delete("2026-12-01"); !errors.Is(err, ErrFinal) {
		t.Fatalf("delete of final day: %v", err)
	}
	if err := b.Reopen("2026-12-01", " ", at); err == nil {
		t.Fatal("reopen without a reason")
	}
	if err := b.Reopen("2026-12-01", "card figure typed wrong", at); err != nil {
		t.Fatal(err)
	}
	got, _ := b.Get("2026-12-01")
	if got.Status != StatusDraft || len(got.History) != 3 || !strings.Contains(got.History[2].What, "card figure typed wrong") {
		t.Fatalf("history %+v", got.History)
	}
	// Put keeps the stored history rather than the caller's.
	c.History = nil
	saved, err := b.Put(c, at)
	if err != nil || len(saved.History) != 3 {
		t.Fatalf("history lost on put: %v %+v", err, saved.History)
	}
	if err := b.Delete("2026-12-01"); err != nil {
		t.Fatal(err)
	}
}

func TestFinaliseRefusesErrors(t *testing.T) {
	b := NewBook(India)
	c := cafeDay(t, b, "2026-12-01")
	c.Counted = false
	if _, err := b.Put(c, at); err != nil {
		t.Fatal(err)
	}
	r, err := b.Finalise("2026-12-01", "", at)
	if err == nil || r.CanFinalise || !strings.Contains(err.Error(), "not been counted") {
		t.Fatalf("finalised an uncounted day: %v", err)
	}
	if _, err := b.Finalise("2026-11-30", "", at); err == nil {
		t.Fatal("finalised a missing day")
	}
}

func TestSetStatementOnFinalDay(t *testing.T) {
	b := NewBook(India)
	putFinal(t, b, cafeDay(t, b, "2026-12-01"))
	if err := b.SetStatement("2026-12-01", "upi", m(350000), "", at); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStatement("2026-12-01", "cash", m(1), "", at); err == nil {
		t.Fatal("cash statement accepted")
	}
	if err := b.SetStatement("2026-12-01", "upi", m(-1), "", at); err == nil {
		t.Fatal("negative statement accepted")
	}
	_, r, _ := b.Recon("2026-12-01")
	if r.Tenders[1].State != TenderMatched {
		t.Fatalf("UPI %+v", r.Tenders[1])
	}
	c, _ := b.Get("2026-12-01")
	if c.Status != StatusFinal {
		t.Fatal("statement reopened the day")
	}
}

func TestMonthBook(t *testing.T) {
	b := NewBook(India)
	d1 := cafeDay(t, b, "2026-12-01")
	d1.FirstInvoice, d1.LastInvoice, d1.ZNumber = 1, 50, 1
	putFinal(t, b, d1)
	d2 := cafeDay(t, b, "2026-12-02")
	d2.FirstInvoice, d2.LastInvoice, d2.ZNumber = 51, 90, 2
	d2.Count[3].Count = 0 // ₹100 short
	d2.VarianceNote = "short, under review"
	putFinal(t, b, d2)
	d4 := cafeDay(t, b, "2026-12-04") // draft, not in totals
	if _, err := b.Put(d4, at); err != nil {
		t.Fatal(err)
	}
	other := cafeDay(t, b, "2026-11-30")
	if _, err := b.Put(other, at); err != nil {
		t.Fatal(err)
	}

	mb, err := b.Month("2026-12", time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(mb.Rows) != 2 || mb.Totals.NetSales != 2000000 || mb.Totals.Tax["gst5"] != 95238 || mb.Totals.Taxable["gst5"] != 1904762 {
		t.Fatalf("totals %+v", mb.Totals)
	}
	if mb.Totals.Tenders["cash"] != 800000 || mb.Totals.Variance != -10000 {
		t.Fatalf("tenders/variance %+v", mb.Totals)
	}
	if mb.Totals.FirstInvoice != 1 || mb.Totals.LastInvoice != 90 {
		t.Fatalf("invoice range %d-%d", mb.Totals.FirstInvoice, mb.Totals.LastInvoice)
	}
	if strings.Join(mb.Drafts, ",") != "2026-12-04" || strings.Join(mb.MissingDays, ",") != "2026-12-03,2026-12-05" {
		t.Fatalf("drafts %v missing %v", mb.Drafts, mb.MissingDays)
	}
	if mb.Unverified != 6 {
		t.Fatalf("unverified %d", mb.Unverified)
	}

	var buf bytes.Buffer
	if err := mb.WriteCSV(&buf); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 {
		t.Fatalf("csv rows %d", len(rows))
	}
	head := strings.Join(rows[0], ",")
	if !strings.Contains(head, "gst5_taxable,gst5_tax") || strings.Contains(head, "nil_tax,") || !strings.Contains(head, "tender_swiggy") {
		t.Fatalf("header %s", head)
	}
	last := rows[3]
	if last[0] != "TOTAL" || last[7] != "20000.00" || last[len(last)-1] != "-100.00" {
		t.Fatalf("total row %v", last)
	}
	if _, err := b.Month("2026-13", time.Now()); err == nil {
		t.Fatal("bad month accepted")
	}
}

func TestVarianceLogFlagsRepeatShortages(t *testing.T) {
	b := NewBook(India)
	for i, day := range []string{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04"} {
		c := cafeDay(t, b, day)
		if i < 3 {
			c.Cashier = "Kiran"
			c.Count[3].Count = 8 // ₹20 short each day
			if i < 2 {
				c.VarianceNote = "miscount"
			}
		}
		if i == 3 {
			c.Tenders[2].Statement = m(149000)
		}
		if _, err := b.Put(c, at); err != nil {
			t.Fatal(err)
		}
	}
	log, err := b.Variances("2026-12-01", "2026-12-31", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 4 || log.NetCash != -6000 || log.NetTenders != -1000 || log.Unexplained != 2 {
		t.Fatalf("log %+v", log)
	}
	if log.Cashiers[0].Cashier != "Kiran" || !log.Cashiers[0].Flagged || log.Cashiers[0].Shorts != 3 || log.Cashiers[0].TotalShort != 6000 {
		t.Fatalf("kiran %+v", log.Cashiers[0])
	}
	if log.Cashiers[1].Flagged {
		t.Fatalf("asha flagged %+v", log.Cashiers[1])
	}
	if _, err := b.Variances("2026-12-31", "2026-12-01", 3); err == nil {
		t.Fatal("reversed range accepted")
	}
}

func TestZReportText(t *testing.T) {
	b := NewBook(Philippines)
	b.Settings.Business, b.Settings.TaxID = "Kape ni Lola", "123-456-789-000"
	c, _ := b.Draft("2026-12-01")
	c.GrossSales = 1120000
	c.Taxes = []TaxLine{{Class: "vat12", Taxable: 1000000, Tax: 120000}}
	c.Tenders = []TenderLine{{Tender: "cash", POS: 620000}, {Tender: "gcash", POS: 500000, Statement: m(499000)}}
	c.OpeningFloat = 300000
	c.Count = []DenomCount{{Value: 100000, Count: 9}, {Value: 2000, Count: 10}}
	c.Counted, c.FloatKept = true, 300000
	if _, err := b.Put(c, at); err != nil {
		t.Fatal(err)
	}
	z, ok := b.ZReportFor("2026-12-01")
	if !ok {
		t.Fatal("no report")
	}
	text := z.Text()
	for _, want := range []string{"Kape ni Lola", "TIN 123-456-789-000", "NET SALES", "₱11200.00", "GCash *", "VARIANCE (balanced)", "[error] GCash"} {
		if !strings.Contains(text, want) {
			t.Errorf("report missing %q:\n%s", want, text)
		}
	}
}

func TestSettingsNormalise(t *testing.T) {
	s := DefaultSettings(Philippines)
	s.Denominations = []Money{100, 100000, 25, 100}
	s.Tenders = s.Tenders[1:] // drop cash
	if err := s.Normalise(); err != nil {
		t.Fatal(err)
	}
	if s.Tenders[0].Code != CashTender || len(s.Denominations) != 3 || s.Denominations[0] != 100000 {
		t.Fatalf("%+v", s)
	}
	bad := []func(*Settings){
		func(s *Settings) { s.Market = "US" },
		func(s *Settings) { s.Tenders = append(s.Tenders, Tender{Code: "GCASH", Kind: KindDigital}) },
		func(s *Settings) { s.Tenders[1].Kind = KindCash },
		func(s *Settings) { s.TaxClasses[0].RateBP = 20000 },
		func(s *Settings) { s.Denominations = []Money{0} },
		func(s *Settings) { s.CashTolerance = -1 },
	}
	for i, f := range bad {
		x := DefaultSettings(Philippines)
		f(&x)
		if err := x.Normalise(); err == nil {
			t.Errorf("bad settings %d accepted", i)
		}
	}
}

func TestSetSettingsGuardsStoredDays(t *testing.T) {
	b := NewBook(India)
	if _, err := b.Put(cafeDay(t, b, "2026-12-01"), at); err != nil {
		t.Fatal(err)
	}
	if err := b.SetSettings(DefaultSettings(Philippines)); err == nil {
		t.Fatal("market switched with days recorded")
	}
	s := DefaultSettings(India)
	s.Tenders = s.Tenders[:3] // drops swiggy, which the day used
	if err := b.SetSettings(s); err == nil || !strings.Contains(err.Error(), "swiggy") {
		t.Fatalf("removed a used tender: %v", err)
	}
	s = DefaultSettings(India)
	s.TaxClasses = s.TaxClasses[:1] // gst18 and nil are unused
	s.Business = "  Chai Point  "
	if err := b.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	c, _ := b.Get("2026-12-01")
	if b.Settings.Business != "Chai Point" || len(c.Taxes) != 1 {
		t.Fatalf("%q %+v", b.Settings.Business, c.Taxes)
	}
}
