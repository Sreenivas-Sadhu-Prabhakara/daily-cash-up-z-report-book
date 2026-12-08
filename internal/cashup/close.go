package cashup

import (
	"fmt"
	"strings"
	"time"
)

// Status of a day's close.
const (
	StatusDraft = "draft"
	StatusFinal = "final"
)

// Kinds of cash that leaves the drawer during the day without being a sale.
const (
	MovePaidOut = "paidout" // petty expense paid from the drawer
	MoveRefund  = "refund"  // cash handed back to a customer
	MoveDrop    = "drop"    // cash lifted to the safe or bank mid-shift
	MovePaidIn  = "paidin"  // cash added to the drawer (change top-up)
)

// TenderLine is what the POS says was taken in one tender, and — once the
// settlement or aggregator statement is in — what the statement says.
type TenderLine struct {
	Tender string `json:"tender"`
	POS    Money  `json:"pos"`
	// Statement is nil until the owner has checked the PSP, bank or aggregator
	// figure. Settlements often arrive a day or two later.
	Statement *Money `json:"statement,omitempty"`
	Note      string `json:"note,omitempty"`
}

// TaxLine is one tax class from the POS Z-reading.
type TaxLine struct {
	Class   string `json:"class"`
	Taxable Money  `json:"taxable"`
	Tax     Money  `json:"tax"`
}

// DenomCount is how many of one note or coin are in the drawer.
type DenomCount struct {
	Value Money `json:"value"`
	Count int64 `json:"count"`
}

// CashMove is cash in or out of the drawer that is not a sale.
type CashMove struct {
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Amount      Money  `json:"amount"`
}

// Event is one line of a close's audit trail.
type Event struct {
	At   string `json:"at"`
	What string `json:"what"`
}

// Close is one business day's cash-up: the POS Z-reading figures, the drawer
// count and the explanation of any difference.
type Close struct {
	Date    string `json:"date"` // YYYY-MM-DD, the business day
	Cashier string `json:"cashier"`
	Manager string `json:"manager"`

	// From the POS end-of-day (Z) reading.
	ZNumber           int64     `json:"zNumber"`
	FirstInvoice      int64     `json:"firstInvoice"`
	LastInvoice       int64     `json:"lastInvoice"`
	VoidCount         int64     `json:"voidCount"`
	VoidAmount        Money     `json:"voidAmount"`
	OpeningGrandTotal Money     `json:"openingGrandTotal"`
	ClosingGrandTotal Money     `json:"closingGrandTotal"`
	GrossSales        Money     `json:"grossSales"`
	Discounts         Money     `json:"discounts"`
	Returns           Money     `json:"returns"`
	Taxes             []TaxLine `json:"taxes"`

	Tenders []TenderLine `json:"tenders"`

	// The drawer.
	OpeningFloat Money        `json:"openingFloat"`
	Moves        []CashMove   `json:"moves"`
	Count        []DenomCount `json:"count"`
	Loose        Money        `json:"loose"` // cash counted as a lump (coin bags, odd coins)
	Counted      bool         `json:"counted"`
	FloatKept    Money        `json:"floatKept"`

	VarianceNote string  `json:"varianceNote"`
	Status       string  `json:"status"`
	History      []Event `json:"history"`
}

// ParseDay checks a YYYY-MM-DD date.
func ParseDay(s string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a date in YYYY-MM-DD form", s)
	}
	return t, nil
}

// NetSales is gross less discounts and returns: what customers actually paid.
func (c *Close) NetSales() Money { return c.GrossSales - c.Discounts - c.Returns }

// CountedCash is the drawer total from the denomination count plus loose cash.
func (c *Close) CountedCash() Money {
	total := c.Loose
	for _, d := range c.Count {
		total += d.Value * Money(d.Count)
	}
	return total
}

// TenderPOS is the POS figure for one tender.
func (c *Close) TenderPOS(code string) Money {
	var total Money
	for _, t := range c.Tenders {
		if t.Tender == code {
			total += t.POS
		}
	}
	return total
}

// Normalise trims text and checks every figure is in range. It does not check
// that figures tie to each other — that is Reconcile's job, and an untied
// draft is still worth saving.
func (c *Close) Normalise(s Settings) error {
	if _, err := ParseDay(c.Date); err != nil {
		return err
	}
	c.Date = strings.TrimSpace(c.Date)
	c.Cashier = strings.TrimSpace(c.Cashier)
	c.Manager = strings.TrimSpace(c.Manager)
	c.VarianceNote = strings.TrimSpace(c.VarianceNote)
	if c.Status != StatusFinal {
		c.Status = StatusDraft
	}

	for _, f := range []struct {
		name string
		v    int64
	}{{"Z number", c.ZNumber}, {"first invoice", c.FirstInvoice}, {"last invoice", c.LastInvoice}, {"void count", c.VoidCount}} {
		if f.v < 0 {
			return fmt.Errorf("%s cannot be negative", f.name)
		}
	}
	for _, f := range []struct {
		name string
		v    Money
	}{
		{"void amount", c.VoidAmount}, {"opening grand total", c.OpeningGrandTotal},
		{"closing grand total", c.ClosingGrandTotal}, {"gross sales", c.GrossSales},
		{"discounts", c.Discounts}, {"returns", c.Returns}, {"opening float", c.OpeningFloat},
		{"loose cash", c.Loose}, {"float kept", c.FloatKept},
	} {
		if f.v < 0 {
			return fmt.Errorf("%s cannot be negative", f.name)
		}
		if f.v > maxMoney {
			return fmt.Errorf("%s is too large", f.name)
		}
	}

	seen := map[string]bool{}
	var tenders []TenderLine
	for _, t := range c.Tenders {
		t.Tender = strings.ToLower(strings.TrimSpace(t.Tender))
		t.Note = strings.TrimSpace(t.Note)
		if _, ok := s.Tender(t.Tender); !ok {
			return fmt.Errorf("tender %q is not in settings", t.Tender)
		}
		if seen[t.Tender] {
			return fmt.Errorf("tender %q appears twice", t.Tender)
		}
		seen[t.Tender] = true
		if t.POS < 0 {
			return fmt.Errorf("%s sales cannot be negative; record refunds separately", t.Tender)
		}
		if t.Statement != nil && *t.Statement < 0 {
			return fmt.Errorf("%s statement amount cannot be negative", t.Tender)
		}
		if t.Tender == CashTender {
			t.Statement = nil // cash is proved by the count, not a statement
		}
		tenders = append(tenders, t)
	}
	c.Tenders = tenders

	seen = map[string]bool{}
	for i := range c.Taxes {
		t := &c.Taxes[i]
		t.Class = strings.ToLower(strings.TrimSpace(t.Class))
		if _, ok := s.TaxClass(t.Class); !ok {
			return fmt.Errorf("tax class %q is not in settings", t.Class)
		}
		if seen[t.Class] {
			return fmt.Errorf("tax class %q appears twice", t.Class)
		}
		seen[t.Class] = true
		if t.Taxable < 0 || t.Tax < 0 {
			return fmt.Errorf("tax class %q cannot have negative figures", t.Class)
		}
	}

	for i := range c.Moves {
		m := &c.Moves[i]
		m.Description = strings.TrimSpace(m.Description)
		switch m.Kind {
		case MovePaidOut, MoveRefund, MoveDrop, MovePaidIn:
		default:
			return fmt.Errorf("cash movement %d has kind %q", i+1, m.Kind)
		}
		if m.Amount <= 0 {
			return fmt.Errorf("cash movement %d needs a positive amount", i+1)
		}
		if m.Kind == MovePaidOut && m.Description == "" {
			return fmt.Errorf("paid-out %d needs a description of what it paid for", i+1)
		}
	}

	seenD := map[Money]bool{}
	var count []DenomCount
	for _, d := range c.Count {
		if d.Count < 0 {
			return fmt.Errorf("count of %s cannot be negative", d.Value)
		}
		if d.Value <= 0 {
			return fmt.Errorf("denomination %s must be positive", d.Value)
		}
		if d.Count > 1_000_000 {
			return fmt.Errorf("count of %s is implausibly large", d.Value)
		}
		if seenD[d.Value] {
			return fmt.Errorf("denomination %s appears twice", d.Value)
		}
		seenD[d.Value] = true
		if d.Count > 0 {
			count = append(count, d)
		}
	}
	c.Count = count
	return nil
}
