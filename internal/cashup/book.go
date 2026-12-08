package cashup

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Book is the whole data file: the settings and one close per business day.
// One book is one outlet; run a second data file for a second outlet.
type Book struct {
	Settings Settings `json:"settings"`
	Closes   []Close  `json:"closes"`
}

// ErrFinal is returned when something tries to change a finalised day.
var ErrFinal = errors.New("this day is finalised; reopen it with a reason to change it")

// NewBook starts an empty book for a market.
func NewBook(m Market) *Book {
	return &Book{Settings: DefaultSettings(m), Closes: []Close{}}
}

// Normalise sorts closes by date and fills anything a hand-edited file left out.
func (b *Book) Normalise() error {
	if b.Settings.Market == "" {
		b.Settings = DefaultSettings(India)
	}
	if err := b.Settings.Normalise(); err != nil {
		return err
	}
	if b.Closes == nil {
		b.Closes = []Close{}
	}
	sort.SliceStable(b.Closes, func(i, j int) bool { return b.Closes[i].Date < b.Closes[j].Date })
	for i := 1; i < len(b.Closes); i++ {
		if b.Closes[i].Date == b.Closes[i-1].Date {
			return fmt.Errorf("the data file has two closes for %s", b.Closes[i].Date)
		}
	}
	return nil
}

func (b *Book) index(date string) int {
	for i := range b.Closes {
		if b.Closes[i].Date == date {
			return i
		}
	}
	return -1
}

// Get returns a copy of the close for a date.
func (b *Book) Get(date string) (Close, bool) {
	if i := b.index(date); i >= 0 {
		return b.Closes[i], true
	}
	return Close{}, false
}

// Previous is the closest close before date, or nil.
func (b *Book) Previous(date string) *Close {
	var prev *Close
	for i := range b.Closes {
		if b.Closes[i].Date >= date {
			break
		}
		prev = &b.Closes[i]
	}
	return prev
}

// Draft is a fresh close for a date, carried forward from the day before:
// the float left in the drawer, the next Z number and invoice, the grand
// total, and one empty line for every tender and tax class.
func (b *Book) Draft(date string) (Close, error) {
	if _, err := ParseDay(date); err != nil {
		return Close{}, err
	}
	if c, ok := b.Get(date); ok {
		return c, nil
	}
	c := Close{Date: date, Status: StatusDraft, OpeningFloat: b.Settings.DefaultFloat, FloatKept: b.Settings.DefaultFloat}
	if prev := b.Previous(date); prev != nil {
		c.Cashier = prev.Cashier
		c.Manager = prev.Manager
		if prev.Counted {
			c.OpeningFloat = prev.FloatKept
			c.FloatKept = prev.FloatKept
		}
		if prev.ZNumber > 0 {
			c.ZNumber = prev.ZNumber + 1
		}
		if prev.LastInvoice > 0 {
			c.FirstInvoice = prev.LastInvoice + 1
		}
		c.OpeningGrandTotal = prev.ClosingGrandTotal
	}
	for _, t := range b.Settings.Tenders {
		c.Tenders = append(c.Tenders, TenderLine{Tender: t.Code})
	}
	for _, t := range b.Settings.TaxClasses {
		c.Taxes = append(c.Taxes, TaxLine{Class: t.Code})
	}
	for _, d := range b.Settings.Denominations {
		c.Count = append(c.Count, DenomCount{Value: d})
	}
	return c, nil
}

// Put saves a draft. A finalised day cannot be overwritten. History and
// status are kept from the stored copy, never taken from the caller.
func (b *Book) Put(c Close, at string) (Close, error) {
	if err := c.Normalise(b.Settings); err != nil {
		return Close{}, err
	}
	i := b.index(c.Date)
	if i >= 0 && b.Closes[i].Status == StatusFinal {
		return Close{}, ErrFinal
	}
	c.Status = StatusDraft
	if i >= 0 {
		c.History = b.Closes[i].History
		b.Closes[i] = c
	} else {
		c.History = []Event{{At: at, What: "draft started"}}
		b.Closes = append(b.Closes, c)
		sort.SliceStable(b.Closes, func(x, y int) bool { return b.Closes[x].Date < b.Closes[y].Date })
	}
	return c, nil
}

// Finalise locks a day once its reconciliation has no errors.
func (b *Book) Finalise(date, by, at string) (Recon, error) {
	i := b.index(date)
	if i < 0 {
		return Recon{}, fmt.Errorf("there is no close for %s", date)
	}
	c := &b.Closes[i]
	if c.Status == StatusFinal {
		return Recon{}, ErrFinal
	}
	r := Reconcile(b.Settings, c, b.Previous(date))
	if !r.CanFinalise {
		var msgs []string
		for _, ch := range r.Checks {
			if ch.Level == LevelError {
				msgs = append(msgs, ch.Message)
			}
		}
		return r, fmt.Errorf("cannot finalise %s: %s", date, strings.Join(msgs, " "))
	}
	c.Status = StatusFinal
	who := strings.TrimSpace(by)
	if who == "" {
		who = c.Manager
	}
	c.History = append(c.History, Event{At: at, What: "finalised by " + nonEmpty(who, "(no name)") + " — variance " + r.Variance.String()})
	return r, nil
}

// Reopen unlocks a finalised day. A reason is required and kept, because a
// day that was closed and then changed is exactly what an owner checking for
// skimming wants to see.
func (b *Book) Reopen(date, reason, at string) error {
	i := b.index(date)
	if i < 0 {
		return fmt.Errorf("there is no close for %s", date)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return errors.New("give a reason for reopening a finalised day")
	}
	c := &b.Closes[i]
	if c.Status != StatusFinal {
		return fmt.Errorf("%s is not finalised", date)
	}
	c.Status = StatusDraft
	c.History = append(c.History, Event{At: at, What: "reopened: " + reason})
	return nil
}

// SetStatement records a settlement or aggregator figure on a day, final or
// not: statements arrive after the day is closed, and recording one changes
// no figure the drawer count depends on. It is logged in the history.
func (b *Book) SetStatement(date, tender string, amount *Money, note, at string) error {
	i := b.index(date)
	if i < 0 {
		return fmt.Errorf("there is no close for %s", date)
	}
	if tender == CashTender {
		return errors.New("cash is proved by the drawer count, not a statement")
	}
	if _, ok := b.Settings.Tender(tender); !ok {
		return fmt.Errorf("tender %q is not in settings", tender)
	}
	if amount != nil && *amount < 0 {
		return errors.New("a statement amount cannot be negative")
	}
	c := &b.Closes[i]
	j := -1
	for k := range c.Tenders {
		if c.Tenders[k].Tender == tender {
			j = k
		}
	}
	if j < 0 {
		c.Tenders = append(c.Tenders, TenderLine{Tender: tender})
		j = len(c.Tenders) - 1
	}
	c.Tenders[j].Statement = amount
	c.Tenders[j].Note = strings.TrimSpace(note)
	what := "statement for " + tender + " cleared"
	if amount != nil {
		what = "statement for " + tender + " recorded: " + amount.String()
	}
	c.History = append(c.History, Event{At: at, What: what})
	return nil
}

// Delete removes a draft. A finalised day has to be reopened first.
func (b *Book) Delete(date string) error {
	i := b.index(date)
	if i < 0 {
		return fmt.Errorf("there is no close for %s", date)
	}
	if b.Closes[i].Status == StatusFinal {
		return ErrFinal
	}
	b.Closes = append(b.Closes[:i], b.Closes[i+1:]...)
	return nil
}

// Recon reconciles one stored day against its predecessor.
func (b *Book) Recon(date string) (Close, Recon, bool) {
	i := b.index(date)
	if i < 0 {
		return Close{}, Recon{}, false
	}
	return b.Closes[i], Reconcile(b.Settings, &b.Closes[i], b.Previous(date)), true
}

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// SetSettings replaces the settings. A tender or tax class that a stored day
// still uses cannot be removed, and the market cannot change once days are
// recorded, because the old days' figures would be read in the wrong currency.
func (b *Book) SetSettings(s Settings) error {
	if err := s.Normalise(); err != nil {
		return err
	}
	if len(b.Closes) > 0 && s.Market != b.Settings.Market {
		return errors.New("the market cannot change once days are recorded; start a new data file instead")
	}
	for _, c := range b.Closes {
		for _, t := range c.Tenders {
			if _, ok := s.Tender(t.Tender); !ok && (t.POS != 0 || t.Statement != nil) {
				return fmt.Errorf("tender %q is used on %s and cannot be removed", t.Tender, c.Date)
			}
		}
		for _, t := range c.Taxes {
			if _, ok := s.TaxClass(t.Class); !ok && (t.Taxable != 0 || t.Tax != 0) {
				return fmt.Errorf("tax class %q is used on %s and cannot be removed", t.Class, c.Date)
			}
		}
	}
	// Drop the empty lines of anything removed, so every stored day stays valid.
	for i := range b.Closes {
		c := &b.Closes[i]
		var tenders []TenderLine
		for _, t := range c.Tenders {
			if _, ok := s.Tender(t.Tender); ok {
				tenders = append(tenders, t)
			}
		}
		c.Tenders = tenders
		var taxes []TaxLine
		for _, t := range c.Taxes {
			if _, ok := s.TaxClass(t.Class); ok {
				taxes = append(taxes, t)
			}
		}
		c.Taxes = taxes
	}
	b.Settings = s
	return nil
}
