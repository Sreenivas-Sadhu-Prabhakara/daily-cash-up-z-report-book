package cashup

import "fmt"

// Check levels. An error blocks finalising the day; a warning is printed on
// the Z-report; info is a reminder.
const (
	LevelError = "error"
	LevelWarn  = "warn"
	LevelInfo  = "info"
)

// Cash drawer outcomes.
const (
	CashBalanced   = "balanced"
	CashShort      = "short"
	CashOver       = "over"
	CashNotCounted = "not-counted"
)

// Tender statement outcomes.
const (
	TenderMatched    = "matched"
	TenderMismatch   = "mismatch"
	TenderUnverified = "unverified"
	TenderCounted    = "counted" // cash: proved by the drawer count
)

// Check is one finding about a close.
type Check struct {
	Code    string `json:"code"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// TaxCheck compares a tax line with taxable × rate.
type TaxCheck struct {
	Class    string `json:"class"`
	Label    string `json:"label"`
	RateBP   int64  `json:"rateBP"`
	Taxable  Money  `json:"taxable"`
	Tax      Money  `json:"tax"`
	Expected Money  `json:"expected"`
	Diff     Money  `json:"diff"`
	OK       bool   `json:"ok"`
}

// TenderCheck is one tender's POS figure against its statement.
type TenderCheck struct {
	Tender    string     `json:"tender"`
	Label     string     `json:"label"`
	Kind      TenderKind `json:"kind"`
	POS       Money      `json:"pos"`
	Statement *Money     `json:"statement,omitempty"`
	Diff      Money      `json:"diff"` // statement − POS
	State     string     `json:"state"`
	Note      string     `json:"note,omitempty"`
}

// Recon is everything worked out from a close.
type Recon struct {
	NetSales     Money         `json:"netSales"`
	TaxableTotal Money         `json:"taxableTotal"`
	TaxTotal     Money         `json:"taxTotal"`
	TaxLines     []TaxCheck    `json:"taxLines"`
	TenderTotal  Money         `json:"tenderTotal"`
	Tenders      []TenderCheck `json:"tenders"`

	CashSales    Money  `json:"cashSales"`
	PaidOuts     Money  `json:"paidOuts"`
	Refunds      Money  `json:"refunds"`
	Drops        Money  `json:"drops"`
	PaidIns      Money  `json:"paidIns"`
	ExpectedCash Money  `json:"expectedCash"`
	CountedCash  Money  `json:"countedCash"`
	Variance     Money  `json:"variance"` // counted − expected; negative is short
	CashState    string `json:"cashState"`
	Deposit      Money  `json:"deposit"` // counted − float kept: what goes to the bank

	Checks      []Check `json:"checks"`
	CanFinalise bool    `json:"canFinalise"`
}

// Reconcile works out the day. prev is the closest earlier close (final or
// not), used for the continuity checks that catch a skipped invoice, a reset
// grand total or a float that did not carry over; nil on the first day.
func Reconcile(s Settings, c *Close, prev *Close) Recon {
	r := Recon{NetSales: c.NetSales(), TaxLines: []TaxCheck{}, Tenders: []TenderCheck{}, Checks: []Check{}}
	add := func(level, code, format string, args ...any) {
		r.Checks = append(r.Checks, Check{Code: code, Level: level, Message: fmt.Sprintf(format, args...)})
	}
	cur := s.Currency()
	money := func(m Money) string {
		if m < 0 {
			return "-" + cur + (-m).String()
		}
		return cur + m.String()
	}

	// ----- sales: gross → net, and the tax summary -----
	if c.Discounts+c.Returns > c.GrossSales {
		add(LevelError, "net-negative", "Discounts and returns (%s) exceed gross sales (%s).", money(c.Discounts+c.Returns), money(c.GrossSales))
	}
	for _, t := range c.Taxes {
		class, _ := s.TaxClass(t.Class)
		expected := t.Taxable.MulRateBP(class.RateBP)
		tc := TaxCheck{Class: t.Class, Label: class.Label, RateBP: class.RateBP, Taxable: t.Taxable, Tax: t.Tax, Expected: expected, Diff: t.Tax - expected}
		tc.OK = tc.Diff.Abs() <= s.TaxTolerance
		if !tc.OK {
			add(LevelWarn, "tax-rate", "%s: tax %s is not %s × %s = %s (off by %s). Check the POS tax setup or the figures typed in.",
				class.Label, money(t.Tax), money(t.Taxable), pct(class.RateBP), money(expected), money(tc.Diff))
		}
		r.TaxLines = append(r.TaxLines, tc)
		r.TaxableTotal += t.Taxable
		r.TaxTotal += t.Tax
	}
	if len(c.Taxes) > 0 {
		if diff := r.TaxableTotal + r.TaxTotal - r.NetSales; diff.Abs() > s.TaxTolerance {
			add(LevelWarn, "tax-tie", "Taxable sales plus tax (%s) do not add up to net sales (%s); difference %s.",
				money(r.TaxableTotal+r.TaxTotal), money(r.NetSales), money(diff))
		}
	} else if r.NetSales > 0 {
		add(LevelWarn, "no-tax", "No tax summary entered. The monthly sales book needs taxable sales and tax by rate.")
	}

	// ----- tenders: do they add to net sales, and do statements agree -----
	for _, line := range c.Tenders {
		t, _ := s.Tender(line.Tender)
		tc := TenderCheck{Tender: t.Code, Label: t.Label, Kind: t.Kind, POS: line.POS, Statement: line.Statement, Note: line.Note}
		switch {
		case t.Kind == KindCash:
			tc.State = TenderCounted
		case line.Statement == nil:
			tc.State = TenderUnverified
		default:
			tc.Diff = *line.Statement - line.POS
			if tc.Diff == 0 {
				tc.State = TenderMatched
			} else {
				tc.State = TenderMismatch
				level := LevelWarn
				if line.Note == "" {
					level = LevelError
				}
				add(level, "tender-mismatch", "%s: statement %s vs POS %s (difference %s)%s.", t.Label, money(*line.Statement), money(line.POS), money(tc.Diff), noteSuffix(line.Note))
			}
		}
		r.TenderTotal += line.POS
		r.Tenders = append(r.Tenders, tc)
	}
	if diff := r.TenderTotal - r.NetSales; diff != 0 {
		add(LevelError, "tender-tie", "Tenders add to %s but net sales are %s; difference %s. Every sale must be paid in some tender.",
			money(r.TenderTotal), money(r.NetSales), money(diff))
	}
	unverified := 0
	for _, t := range r.Tenders {
		if t.State == TenderUnverified && t.POS > 0 {
			unverified++
		}
	}
	if unverified > 0 {
		add(LevelInfo, "unverified", "%d non-cash tender(s) not yet matched to a settlement or aggregator statement. You can finalise and add them later.", unverified)
	}

	// ----- the drawer -----
	r.CashSales = c.TenderPOS(CashTender)
	for _, m := range c.Moves {
		switch m.Kind {
		case MovePaidOut:
			r.PaidOuts += m.Amount
		case MoveRefund:
			r.Refunds += m.Amount
		case MoveDrop:
			r.Drops += m.Amount
		case MovePaidIn:
			r.PaidIns += m.Amount
		}
	}
	r.ExpectedCash = c.OpeningFloat + r.CashSales + r.PaidIns - r.PaidOuts - r.Refunds - r.Drops
	r.CountedCash = c.CountedCash()
	if !c.Counted {
		r.CashState = CashNotCounted
		add(LevelError, "not-counted", "The drawer has not been counted. Count it before closing the day.")
	} else {
		r.Variance = r.CountedCash - r.ExpectedCash
		switch {
		case r.Variance.Abs() <= s.CashTolerance:
			r.CashState = CashBalanced
		case r.Variance < 0:
			r.CashState = CashShort
		default:
			r.CashState = CashOver
		}
		if r.CashState != CashBalanced {
			level := LevelWarn
			if c.VarianceNote == "" {
				level = LevelError
			}
			add(level, "cash-variance", "Drawer is %s by %s (expected %s, counted %s)%s.", r.CashState, money(r.Variance.Abs()), money(r.ExpectedCash), money(r.CountedCash), noteSuffix(c.VarianceNote))
		}
		if c.FloatKept > r.CountedCash {
			add(LevelError, "float-kept", "Float kept (%s) is more than the cash counted (%s).", money(c.FloatKept), money(r.CountedCash))
		} else {
			r.Deposit = r.CountedCash - c.FloatKept
		}
	}
	if r.ExpectedCash < 0 {
		add(LevelError, "expected-negative", "More cash left the drawer (%s) than the float and cash sales put in (%s).",
			money(r.PaidOuts+r.Refunds+r.Drops), money(c.OpeningFloat+r.CashSales+r.PaidIns))
	}

	// ----- invoice numbers, Z counter, grand total -----
	if c.FirstInvoice > 0 || c.LastInvoice > 0 {
		if c.FirstInvoice == 0 || c.LastInvoice == 0 {
			add(LevelWarn, "invoice-range", "Enter both the first and last invoice number of the day.")
		} else if c.LastInvoice < c.FirstInvoice {
			add(LevelError, "invoice-range", "Last invoice %d is before first invoice %d.", c.LastInvoice, c.FirstInvoice)
		}
	}
	if c.ClosingGrandTotal > 0 || c.OpeningGrandTotal > 0 {
		moved := c.ClosingGrandTotal - c.OpeningGrandTotal
		basis, basisName := c.GrossSales, "gross sales"
		if s.GrandTotalBasis == "net" {
			basis, basisName = r.NetSales, "net sales"
		}
		if moved < 0 {
			add(LevelError, "grand-total", "Closing grand total %s is below opening %s. An accumulated grand total never goes down; a reset must be explained.", money(c.ClosingGrandTotal), money(c.OpeningGrandTotal))
		} else if moved != basis {
			add(LevelWarn, "grand-total", "Grand total moved by %s but %s are %s; difference %s.", money(moved), basisName, money(basis), money(moved-basis))
		}
	}
	if prev != nil {
		if c.FirstInvoice > 0 && prev.LastInvoice > 0 {
			switch want := prev.LastInvoice + 1; {
			case c.FirstInvoice > want:
				add(LevelWarn, "invoice-gap", "Invoices %d to %d are missing between %s and today. A gap in the sequence is the first thing to explain.", want, c.FirstInvoice-1, prev.Date)
			case c.FirstInvoice < want:
				add(LevelWarn, "invoice-overlap", "Today's first invoice %d overlaps %s, which ended at %d.", c.FirstInvoice, prev.Date, prev.LastInvoice)
			}
		}
		if c.ZNumber > 0 && prev.ZNumber > 0 && c.ZNumber != prev.ZNumber+1 {
			add(LevelWarn, "z-sequence", "Z number %d does not follow %s's Z %d.", c.ZNumber, prev.Date, prev.ZNumber)
		}
		if c.OpeningGrandTotal > 0 && prev.ClosingGrandTotal > 0 && c.OpeningGrandTotal != prev.ClosingGrandTotal {
			add(LevelWarn, "grand-total-carry", "Opening grand total %s is not %s's closing %s.", money(c.OpeningGrandTotal), prev.Date, money(prev.ClosingGrandTotal))
		}
		if prev.Counted && c.OpeningFloat != prev.FloatKept {
			add(LevelWarn, "float-carry", "Opening float %s is not the %s left in the drawer on %s.", money(c.OpeningFloat), money(prev.FloatKept), prev.Date)
		}
	}

	r.CanFinalise = true
	for _, ch := range r.Checks {
		if ch.Level == LevelError {
			r.CanFinalise = false
		}
	}
	return r
}

func noteSuffix(note string) string {
	if note == "" {
		return " — explain it before closing"
	}
	return "; noted: " + note
}

// pct renders basis points as a percentage without floats: 1250 → "12.5%".
func pct(bp int64) string {
	whole, frac := bp/100, bp%100
	switch {
	case frac == 0:
		return fmt.Sprintf("%d%%", whole)
	case frac%10 == 0:
		return fmt.Sprintf("%d.%d%%", whole, frac/10)
	default:
		return fmt.Sprintf("%d.%02d%%", whole, frac)
	}
}
