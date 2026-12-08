package cashup

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

// ZReport is one finalised (or draft) day, laid out for printing and signing.
type ZReport struct {
	Business string `json:"business"`
	TaxID    string `json:"taxId"`
	Address  string `json:"address"`
	Market   Market `json:"market"`
	Currency string `json:"currency"`
	Close    Close  `json:"close"`
	Recon    Recon  `json:"recon"`
}

// ZReportFor builds the report for a stored day.
func (b *Book) ZReportFor(date string) (ZReport, bool) {
	c, r, ok := b.Recon(date)
	if !ok {
		return ZReport{}, false
	}
	s := b.Settings
	return ZReport{Business: s.Business, TaxID: s.TaxID, Address: s.Address, Market: s.Market, Currency: s.Currency(), Close: c, Recon: r}, true
}

// Text renders the Z-report as plain fixed-width text: what a manager signs
// and files with the POS tape.
func (z ZReport) Text() string {
	var b strings.Builder
	line := func(label string, m Money) { fmt.Fprintf(&b, "%-30s %14s\n", label, z.Currency+m.String()) }
	rule := strings.Repeat("-", 45) + "\n"
	taxLabel := "GSTIN"
	if z.Market == Philippines {
		taxLabel = "TIN"
	}
	fmt.Fprintf(&b, "%s\n", nonEmpty(z.Business, "(business name not set)"))
	if z.Address != "" {
		fmt.Fprintf(&b, "%s\n", z.Address)
	}
	if z.TaxID != "" {
		fmt.Fprintf(&b, "%s %s\n", taxLabel, z.TaxID)
	}
	c, r := z.Close, z.Recon
	fmt.Fprintf(&b, "DAILY Z-REPORT  %s  [%s]\n", c.Date, strings.ToUpper(c.Status))
	if c.ZNumber > 0 {
		fmt.Fprintf(&b, "Z no. %d\n", c.ZNumber)
	}
	if c.FirstInvoice > 0 {
		fmt.Fprintf(&b, "Invoices %d to %d", c.FirstInvoice, c.LastInvoice)
		if c.VoidCount > 0 {
			fmt.Fprintf(&b, ", %d void (%s%s)", c.VoidCount, z.Currency, c.VoidAmount)
		}
		b.WriteString("\n")
	}
	b.WriteString(rule)
	line("Gross sales", c.GrossSales)
	line("Less discounts", c.Discounts)
	line("Less returns", c.Returns)
	line("NET SALES", r.NetSales)
	b.WriteString(rule)
	for _, t := range r.TaxLines {
		line(t.Label+" taxable", t.Taxable)
		if t.RateBP > 0 {
			line(t.Label+" tax", t.Tax)
		}
	}
	b.WriteString(rule)
	for _, t := range r.Tenders {
		label := t.Label
		if t.State == TenderMismatch {
			label += " *"
		}
		line(label, t.POS)
	}
	line("TENDER TOTAL", r.TenderTotal)
	b.WriteString(rule)
	line("Opening float", c.OpeningFloat)
	line("+ Cash sales", r.CashSales)
	if r.PaidIns > 0 {
		line("+ Paid in", r.PaidIns)
	}
	line("- Paid out", r.PaidOuts)
	line("- Cash refunds", r.Refunds)
	line("- Drops to safe/bank", r.Drops)
	line("EXPECTED IN DRAWER", r.ExpectedCash)
	line("COUNTED", r.CountedCash)
	line("VARIANCE ("+r.CashState+")", r.Variance)
	line("Float kept", c.FloatKept)
	line("To deposit", r.Deposit)
	if c.ClosingGrandTotal > 0 {
		b.WriteString(rule)
		line("Opening grand total", c.OpeningGrandTotal)
		line("Closing grand total", c.ClosingGrandTotal)
	}
	if c.VarianceNote != "" {
		fmt.Fprintf(&b, "Variance note: %s\n", c.VarianceNote)
	}
	if len(r.Checks) > 0 {
		b.WriteString(rule)
		for _, ch := range r.Checks {
			fmt.Fprintf(&b, "[%s] %s\n", ch.Level, ch.Message)
		}
	}
	b.WriteString(rule)
	fmt.Fprintf(&b, "Cashier: %-14s Manager: %s\n", nonEmpty(c.Cashier, "________"), nonEmpty(c.Manager, "________"))
	return b.String()
}

// MonthRow is one day in the monthly sales book.
type MonthRow struct {
	Date         string           `json:"date"`
	Status       string           `json:"status"`
	ZNumber      int64            `json:"zNumber"`
	FirstInvoice int64            `json:"firstInvoice"`
	LastInvoice  int64            `json:"lastInvoice"`
	GrossSales   Money            `json:"grossSales"`
	Discounts    Money            `json:"discounts"`
	Returns      Money            `json:"returns"`
	NetSales     Money            `json:"netSales"`
	Taxable      map[string]Money `json:"taxable"`
	Tax          map[string]Money `json:"tax"`
	Tenders      map[string]Money `json:"tenders"`
	Variance     Money            `json:"variance"`
	CashState    string           `json:"cashState"`
}

// MonthBook is the month's sales book: one row per finalised day and totals.
// Drafts are listed separately and left out of the totals, so a figure that
// is still moving never reaches a return.
type MonthBook struct {
	Month       string           `json:"month"`
	Currency    string           `json:"currency"`
	TaxClasses  []TaxClass       `json:"taxClasses"`
	Tenders     []Tender         `json:"tenders"`
	Rows        []MonthRow       `json:"rows"`
	Totals      MonthRow         `json:"totals"`
	Drafts      []string         `json:"drafts"`
	MissingDays []string         `json:"missingDays"`
	Unverified  int              `json:"unverified"`
	Mismatched  map[string]Money `json:"mismatched"`
}

// ParseMonth checks a YYYY-MM month.
func ParseMonth(s string) (time.Time, error) {
	t, err := time.Parse("2006-01", strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a month in YYYY-MM form", s)
	}
	return t, nil
}

// Month builds the sales book for a month. today bounds the missing-day list
// so the rest of the current month is not reported as missing.
func (b *Book) Month(month string, today time.Time) (MonthBook, error) {
	start, err := ParseMonth(month)
	if err != nil {
		return MonthBook{}, err
	}
	s := b.Settings
	mb := MonthBook{
		Month: start.Format("2006-01"), Currency: s.Currency(), TaxClasses: s.TaxClasses, Tenders: s.Tenders,
		Rows: []MonthRow{}, Drafts: []string{}, MissingDays: []string{}, Mismatched: map[string]Money{},
		Totals: MonthRow{Date: "TOTAL", Taxable: map[string]Money{}, Tax: map[string]Money{}, Tenders: map[string]Money{}},
	}
	have := map[string]bool{}
	for i := range b.Closes {
		c := &b.Closes[i]
		if !strings.HasPrefix(c.Date, mb.Month+"-") {
			continue
		}
		have[c.Date] = true
		if c.Status != StatusFinal {
			mb.Drafts = append(mb.Drafts, c.Date)
			continue
		}
		r := Reconcile(s, c, b.Previous(c.Date))
		row := MonthRow{
			Date: c.Date, Status: c.Status, ZNumber: c.ZNumber, FirstInvoice: c.FirstInvoice, LastInvoice: c.LastInvoice,
			GrossSales: c.GrossSales, Discounts: c.Discounts, Returns: c.Returns, NetSales: r.NetSales,
			Taxable: map[string]Money{}, Tax: map[string]Money{}, Tenders: map[string]Money{},
			Variance: r.Variance, CashState: r.CashState,
		}
		for _, t := range r.TaxLines {
			row.Taxable[t.Class] += t.Taxable
			row.Tax[t.Class] += t.Tax
			mb.Totals.Taxable[t.Class] += t.Taxable
			mb.Totals.Tax[t.Class] += t.Tax
		}
		for _, t := range r.Tenders {
			row.Tenders[t.Tender] += t.POS
			mb.Totals.Tenders[t.Tender] += t.POS
			if t.State == TenderUnverified && t.POS > 0 {
				mb.Unverified++
			}
			if t.State == TenderMismatch {
				mb.Mismatched[t.Tender] += t.Diff
			}
		}
		mb.Totals.GrossSales += row.GrossSales
		mb.Totals.Discounts += row.Discounts
		mb.Totals.Returns += row.Returns
		mb.Totals.NetSales += row.NetSales
		mb.Totals.Variance += row.Variance
		mb.Rows = append(mb.Rows, row)
	}
	if len(mb.Rows) > 0 {
		mb.Totals.FirstInvoice = mb.Rows[0].FirstInvoice
		mb.Totals.LastInvoice = mb.Rows[len(mb.Rows)-1].LastInvoice
	}
	end := start.AddDate(0, 1, 0)
	limit := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	for d := start; d.Before(end) && !d.After(limit); d = d.AddDate(0, 0, 1) {
		if key := d.Format("2006-01-02"); !have[key] {
			mb.MissingDays = append(mb.MissingDays, key)
		}
	}
	sort.Strings(mb.Drafts)
	return mb, nil
}

// WriteCSV writes the sales book as one CSV: a header, one line per day and
// a total line. Amounts are plain decimals with no currency symbol, so a
// spreadsheet reads them as numbers.
func (mb MonthBook) WriteCSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	header := []string{"date", "z_no", "first_invoice", "last_invoice", "gross_sales", "discounts", "returns", "net_sales"}
	for _, c := range mb.TaxClasses {
		header = append(header, c.Code+"_taxable")
		if c.RateBP > 0 {
			header = append(header, c.Code+"_tax")
		}
	}
	for _, t := range mb.Tenders {
		header = append(header, "tender_"+t.Code)
	}
	header = append(header, "cash_variance")
	if err := cw.Write(header); err != nil {
		return err
	}
	record := func(r MonthRow, z string) []string {
		rec := []string{r.Date, z, num(r.FirstInvoice), num(r.LastInvoice), r.GrossSales.String(), r.Discounts.String(), r.Returns.String(), r.NetSales.String()}
		for _, c := range mb.TaxClasses {
			rec = append(rec, r.Taxable[c.Code].String())
			if c.RateBP > 0 {
				rec = append(rec, r.Tax[c.Code].String())
			}
		}
		for _, t := range mb.Tenders {
			rec = append(rec, r.Tenders[t.Code].String())
		}
		return append(rec, r.Variance.String())
	}
	for _, r := range mb.Rows {
		if err := cw.Write(record(r, num(r.ZNumber))); err != nil {
			return err
		}
	}
	if err := cw.Write(record(mb.Totals, "")); err != nil {
		return err
	}
	cw.Flush()
	return cw.Error()
}

func num(n int64) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}
