package cashup

import (
	"fmt"
	"sort"
	"strings"
)

// Market picks the defaults — currency, notes and coins, tenders, tax classes
// and the wording of the books. Everything it picks is editable.
type Market string

const (
	India       Market = "IN"
	Philippines Market = "PH"
)

// TenderKind groups tenders for the reconciliation: only cash is counted in
// the drawer; everything else is matched against a statement.
type TenderKind string

const (
	KindCash       TenderKind = "cash"
	KindDigital    TenderKind = "digital"    // UPI, GCash, Maya, QR Ph
	KindCard       TenderKind = "card"       // card terminal settlement
	KindAggregator TenderKind = "aggregator" // Swiggy, Zomato, GrabFood, foodpanda
	KindOther      TenderKind = "other"      // vouchers, house account, credit
)

// CashTender is the one tender the drawer count reconciles against.
const CashTender = "cash"

// Tender is a way a customer pays.
type Tender struct {
	Code  string     `json:"code"`
	Label string     `json:"label"`
	Kind  TenderKind `json:"kind"`
}

// TaxClass is one line of the tax summary on a Z-reading: a rate and the
// sales that carry it. RateBP is in basis points (500 = 5%).
type TaxClass struct {
	Code   string `json:"code"`
	Label  string `json:"label"`
	RateBP int64  `json:"rateBP"`
}

// Settings are the owner's own, kept in the data file.
type Settings struct {
	Business      string     `json:"business"`
	TaxID         string     `json:"taxId"` // GSTIN or BIR TIN, printed on the Z-report
	Address       string     `json:"address"`
	Market        Market     `json:"market"`
	Tenders       []Tender   `json:"tenders"`
	TaxClasses    []TaxClass `json:"taxClasses"`
	Denominations []Money    `json:"denominations"`
	// CashTolerance is the drawer variance that is treated as balanced. Zero
	// means every paisa or centavo must be explained.
	CashTolerance Money `json:"cashTolerance"`
	// TaxTolerance absorbs per-invoice rounding when a day's tax is checked
	// against taxable sales × rate.
	TaxTolerance Money `json:"taxTolerance"`
	DefaultFloat Money `json:"defaultFloat"`
	// GrandTotalBasis says which figure the POS accumulated grand total moves
	// by each day: "gross" (before discounts) or "net".
	GrandTotalBasis string `json:"grandTotalBasis"`
}

// Currency is the symbol for the market.
func (s Settings) Currency() string {
	if s.Market == Philippines {
		return "₱"
	}
	return "₹"
}

// DefaultSettings returns the starting point for a market.
func DefaultSettings(m Market) Settings {
	if m != Philippines {
		m = India
	}
	s := Settings{Market: m, CashTolerance: 0, TaxTolerance: 100, GrandTotalBasis: "gross"}
	switch m {
	case India:
		s.DefaultFloat = 200000
		s.Tenders = []Tender{
			{CashTender, "Cash", KindCash},
			{"upi", "UPI", KindDigital},
			{"card", "Card", KindCard},
			{"swiggy", "Swiggy", KindAggregator},
			{"zomato", "Zomato", KindAggregator},
			{"other", "Other / credit", KindOther},
		}
		// Rates are starting points; check current rules for your supply.
		s.TaxClasses = []TaxClass{
			{"gst5", "GST 5%", 500},
			{"gst18", "GST 18%", 1800},
			{"nil", "Nil-rated / exempt", 0},
		}
		// ₹2000 notes were withdrawn from circulation in 2023; add the value
		// back in settings if you still receive them.
		s.Denominations = []Money{50000, 20000, 10000, 5000, 2000, 1000, 500, 200, 100}
	case Philippines:
		s.DefaultFloat = 300000
		s.Tenders = []Tender{
			{CashTender, "Cash", KindCash},
			{"gcash", "GCash", KindDigital},
			{"maya", "Maya", KindDigital},
			{"card", "Card", KindCard},
			{"grabfood", "GrabFood", KindAggregator},
			{"foodpanda", "foodpanda", KindAggregator},
			{"other", "Other / charge", KindOther},
		}
		s.TaxClasses = []TaxClass{
			{"vat12", "VATable sales 12%", 1200},
			{"exempt", "VAT-exempt sales", 0},
			{"zero", "Zero-rated sales", 0},
		}
		s.Denominations = []Money{100000, 50000, 20000, 10000, 5000, 2000, 1000, 500, 100, 25}
	}
	return s
}

// Normalise validates and tidies settings in place. It sorts denominations
// high to low, makes sure a cash tender exists, and rejects duplicates.
func (s *Settings) Normalise() error {
	if s.Market != India && s.Market != Philippines {
		return fmt.Errorf("market %q is not IN or PH", s.Market)
	}
	s.Business = strings.TrimSpace(s.Business)
	s.TaxID = strings.TrimSpace(s.TaxID)
	s.Address = strings.TrimSpace(s.Address)
	if s.GrandTotalBasis != "net" {
		s.GrandTotalBasis = "gross"
	}
	for _, m := range []struct {
		name string
		v    Money
	}{{"cash tolerance", s.CashTolerance}, {"tax tolerance", s.TaxTolerance}, {"default float", s.DefaultFloat}} {
		if m.v < 0 {
			return fmt.Errorf("%s cannot be negative", m.name)
		}
	}

	seen := map[string]bool{}
	hasCash := false
	for i := range s.Tenders {
		t := &s.Tenders[i]
		t.Code = strings.ToLower(strings.TrimSpace(t.Code))
		t.Label = strings.TrimSpace(t.Label)
		if t.Code == "" {
			return fmt.Errorf("tender %d has no code", i+1)
		}
		if seen[t.Code] {
			return fmt.Errorf("tender %q is listed twice", t.Code)
		}
		seen[t.Code] = true
		if t.Label == "" {
			t.Label = t.Code
		}
		switch t.Kind {
		case KindCash, KindDigital, KindCard, KindAggregator, KindOther:
		default:
			return fmt.Errorf("tender %q has kind %q", t.Code, t.Kind)
		}
		if (t.Code == CashTender) != (t.Kind == KindCash) {
			return fmt.Errorf("only the tender with code %q can be of kind cash", CashTender)
		}
		if t.Code == CashTender {
			hasCash = true
		}
	}
	if !hasCash {
		s.Tenders = append([]Tender{{CashTender, "Cash", KindCash}}, s.Tenders...)
	}

	seen = map[string]bool{}
	for i := range s.TaxClasses {
		c := &s.TaxClasses[i]
		c.Code = strings.ToLower(strings.TrimSpace(c.Code))
		c.Label = strings.TrimSpace(c.Label)
		if c.Code == "" {
			return fmt.Errorf("tax class %d has no code", i+1)
		}
		if seen[c.Code] {
			return fmt.Errorf("tax class %q is listed twice", c.Code)
		}
		seen[c.Code] = true
		if c.Label == "" {
			c.Label = c.Code
		}
		if c.RateBP < 0 || c.RateBP > 10000 {
			return fmt.Errorf("tax class %q has rate %d basis points; use 0 to 10000", c.Code, c.RateBP)
		}
	}

	uniq := map[Money]bool{}
	var denoms []Money
	for _, d := range s.Denominations {
		if d <= 0 {
			return fmt.Errorf("denomination %s must be positive", d)
		}
		if !uniq[d] {
			uniq[d] = true
			denoms = append(denoms, d)
		}
	}
	sort.Slice(denoms, func(i, j int) bool { return denoms[i] > denoms[j] })
	s.Denominations = denoms
	return nil
}

// Tender finds a tender by code.
func (s Settings) Tender(code string) (Tender, bool) {
	for _, t := range s.Tenders {
		if t.Code == code {
			return t, true
		}
	}
	return Tender{}, false
}

// TaxClass finds a tax class by code.
func (s Settings) TaxClass(code string) (TaxClass, bool) {
	for _, c := range s.TaxClasses {
		if c.Code == code {
			return c, true
		}
	}
	return TaxClass{}, false
}
