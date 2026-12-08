package cashup

import (
	"strings"
	"testing"
)

func m(v Money) *Money { return &v }

// cafeDay is a balanced Indian cafe day: ₹10,500 gross, ₹500 discount,
// ₹10,000 net at 5% GST, paid cash ₹4,000 / UPI ₹3,500 / card ₹1,500 /
// Swiggy ₹1,000. Float ₹2,000, ₹300 milk paid out, ₹1,000 dropped to the safe,
// so the drawer should hold 2000 + 4000 − 300 − 1000 = ₹4,700.
func cafeDay(t *testing.T, b *Book, date string) Close {
	t.Helper()
	c, err := b.Draft(date)
	if err != nil {
		t.Fatal(err)
	}
	c.Cashier, c.Manager = "Asha", "Ravi"
	c.GrossSales, c.Discounts = 1050000, 50000
	c.Taxes = []TaxLine{{Class: "gst5", Taxable: 952381, Tax: 47619}}
	c.Tenders = []TenderLine{
		{Tender: "cash", POS: 400000},
		{Tender: "upi", POS: 350000},
		{Tender: "card", POS: 150000},
		{Tender: "swiggy", POS: 100000},
	}
	c.OpeningFloat = 200000
	c.Moves = []CashMove{{Kind: MovePaidOut, Description: "milk", Amount: 30000}, {Kind: MoveDrop, Amount: 100000}}
	c.Count = []DenomCount{{Value: 50000, Count: 6}, {Value: 20000, Count: 5}, {Value: 10000, Count: 6}, {Value: 1000, Count: 10}}
	c.Counted = true
	c.FloatKept = 200000
	return c
}

func codes(r Recon) []string {
	var out []string
	for _, c := range r.Checks {
		out = append(out, c.Level+":"+c.Code)
	}
	return out
}

func has(r Recon, level, code string) bool {
	for _, c := range r.Checks {
		if c.Level == level && c.Code == code {
			return true
		}
	}
	return false
}

func TestReconcileBalancedDay(t *testing.T) {
	b := NewBook(India)
	c := cafeDay(t, b, "2026-12-01")
	if err := c.Normalise(b.Settings); err != nil {
		t.Fatal(err)
	}
	r := Reconcile(b.Settings, &c, nil)
	if r.NetSales != 1000000 || r.TenderTotal != 1000000 {
		t.Fatalf("net %s tenders %s", r.NetSales, r.TenderTotal)
	}
	if r.ExpectedCash != 470000 || r.CountedCash != 470000 || r.Variance != 0 || r.CashState != CashBalanced {
		t.Fatalf("drawer expected %s counted %s variance %s state %s", r.ExpectedCash, r.CountedCash, r.Variance, r.CashState)
	}
	if r.Deposit != 270000 {
		t.Fatalf("deposit %s, want 2700.00", r.Deposit)
	}
	if !r.CanFinalise {
		t.Fatalf("balanced day cannot finalise: %v", codes(r))
	}
	if !has(r, LevelInfo, "unverified") {
		t.Fatalf("expected an unverified-statements reminder: %v", codes(r))
	}
	if r.TaxLines[0].Expected != 47619 || !r.TaxLines[0].OK {
		t.Fatalf("tax check %+v", r.TaxLines[0])
	}
}

func TestReconcileShortNeedsNote(t *testing.T) {
	b := NewBook(India)
	c := cafeDay(t, b, "2026-12-01")
	c.Loose = 0
	c.Count[3].Count = 5 // ₹50 short
	_ = c.Normalise(b.Settings)
	r := Reconcile(b.Settings, &c, nil)
	if r.CashState != CashShort || r.Variance != -5000 {
		t.Fatalf("state %s variance %s", r.CashState, r.Variance)
	}
	if r.CanFinalise || !has(r, LevelError, "cash-variance") {
		t.Fatalf("unexplained short must block: %v", codes(r))
	}
	c.VarianceNote = "gave change for ₹500 as ₹550"
	r = Reconcile(b.Settings, &c, nil)
	if !r.CanFinalise || !has(r, LevelWarn, "cash-variance") {
		t.Fatalf("explained short should finalise with a warning: %v", codes(r))
	}
}

func TestReconcileTolerance(t *testing.T) {
	b := NewBook(India)
	b.Settings.CashTolerance = 500
	c := cafeDay(t, b, "2026-12-01")
	c.Loose = 300 // ₹3 over, inside ₹5 tolerance
	r := Reconcile(b.Settings, &c, nil)
	if r.CashState != CashBalanced || r.Variance != 300 || !r.CanFinalise {
		t.Fatalf("state %s variance %s %v", r.CashState, r.Variance, codes(r))
	}
}

func TestReconcileTendersMustTie(t *testing.T) {
	b := NewBook(India)
	c := cafeDay(t, b, "2026-12-01")
	c.Tenders[1].POS = 340000 // UPI ₹100 light
	r := Reconcile(b.Settings, &c, nil)
	if r.CanFinalise || !has(r, LevelError, "tender-tie") {
		t.Fatalf("untied tenders must block: %v", codes(r))
	}
}

func TestReconcileStatementMismatch(t *testing.T) {
	b := NewBook(India)
	c := cafeDay(t, b, "2026-12-01")
	c.Tenders[3].Statement = m(92000) // Swiggy statement ₹80 lower
	r := Reconcile(b.Settings, &c, nil)
	var sw TenderCheck
	for _, tc := range r.Tenders {
		if tc.Tender == "swiggy" {
			sw = tc
		}
	}
	if sw.State != TenderMismatch || sw.Diff != -8000 {
		t.Fatalf("swiggy %+v", sw)
	}
	if r.CanFinalise {
		t.Fatal("unexplained statement mismatch must block")
	}
	c.Tenders[3].Note = "commission deducted at source"
	if r = Reconcile(b.Settings, &c, nil); !r.CanFinalise {
		t.Fatalf("explained mismatch should finalise: %v", codes(r))
	}
	c.Tenders[1].Statement = m(350000)
	r = Reconcile(b.Settings, &c, nil)
	if r.Tenders[1].State != TenderMatched {
		t.Fatalf("UPI %+v", r.Tenders[1])
	}
}

func TestReconcileTaxRateWarning(t *testing.T) {
	b := NewBook(India)
	c := cafeDay(t, b, "2026-12-01")
	c.Taxes[0].Tax = 40000 // not 5% of the taxable value
	c.Taxes[0].Taxable = 960000
	r := Reconcile(b.Settings, &c, nil)
	if !has(r, LevelWarn, "tax-rate") {
		t.Fatalf("wrong tax should warn: %v", codes(r))
	}
}

func TestReconcileNotCounted(t *testing.T) {
	b := NewBook(India)
	c := cafeDay(t, b, "2026-12-01")
	c.Counted = false
	r := Reconcile(b.Settings, &c, nil)
	if r.CashState != CashNotCounted || r.CanFinalise {
		t.Fatalf("%s %v", r.CashState, codes(r))
	}
}

func TestReconcileContinuity(t *testing.T) {
	b := NewBook(India)
	prev := Close{Date: "2026-12-01", ZNumber: 41, LastInvoice: 1200, ClosingGrandTotal: 5000000, Counted: true, FloatKept: 200000}
	c := cafeDay(t, b, "2026-12-02")
	c.ZNumber, c.FirstInvoice, c.LastInvoice = 43, 1205, 1260
	c.OpeningGrandTotal, c.ClosingGrandTotal = 5000100, 6050100
	c.OpeningFloat = 150000
	r := Reconcile(b.Settings, &c, &prev)
	for _, code := range []string{"invoice-gap", "z-sequence", "grand-total-carry", "float-carry"} {
		if !has(r, LevelWarn, code) {
			t.Errorf("missing %s: %v", code, codes(r))
		}
	}
	gap := ""
	for _, ch := range r.Checks {
		if ch.Code == "invoice-gap" {
			gap = ch.Message
		}
	}
	if !strings.Contains(gap, "1201 to 1204") {
		t.Errorf("gap message %q", gap)
	}
	// grand total moved by exactly gross sales: no grand-total warning.
	if has(r, LevelWarn, "grand-total") {
		t.Errorf("grand total should tie to gross: %v", codes(r))
	}
	c.ClosingGrandTotal = 4000000
	if r = Reconcile(b.Settings, &c, &prev); !has(r, LevelError, "grand-total") {
		t.Errorf("a falling grand total must block: %v", codes(r))
	}
}

func TestReconcileFloatKeptAboveCount(t *testing.T) {
	b := NewBook(India)
	c := cafeDay(t, b, "2026-12-01")
	c.FloatKept = 500000
	r := Reconcile(b.Settings, &c, nil)
	if !has(r, LevelError, "float-kept") || r.Deposit != 0 {
		t.Fatalf("%v deposit %s", codes(r), r.Deposit)
	}
}

func TestNormaliseRejects(t *testing.T) {
	s := DefaultSettings(India)
	bad := []Close{
		{Date: "2026-13-01"},
		{Date: "2026-12-01", GrossSales: -1},
		{Date: "2026-12-01", Tenders: []TenderLine{{Tender: "gcash"}}},
		{Date: "2026-12-01", Tenders: []TenderLine{{Tender: "upi"}, {Tender: "UPI"}}},
		{Date: "2026-12-01", Taxes: []TaxLine{{Class: "vat12"}}},
		{Date: "2026-12-01", Moves: []CashMove{{Kind: MovePaidOut, Amount: 100}}},
		{Date: "2026-12-01", Moves: []CashMove{{Kind: "tip", Description: "x", Amount: 100}}},
		{Date: "2026-12-01", Count: []DenomCount{{Value: 50000, Count: -1}}},
	}
	for i, c := range bad {
		if err := c.Normalise(s); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	ok := Close{Date: "2026-12-01", Tenders: []TenderLine{{Tender: "cash", POS: 100, Statement: m(5)}}, Count: []DenomCount{{Value: 100, Count: 0}}}
	if err := ok.Normalise(s); err != nil {
		t.Fatal(err)
	}
	if ok.Tenders[0].Statement != nil || len(ok.Count) != 0 {
		t.Fatalf("cash statement not dropped or zero counts kept: %+v", ok)
	}
}
