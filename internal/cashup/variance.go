package cashup

import (
	"fmt"
	"sort"
)

// VarianceEntry is one unexplained-or-explained difference: a drawer that was
// short or over, or a non-cash tender whose statement disagreed with the POS.
type VarianceEntry struct {
	Date    string `json:"date"`
	Cashier string `json:"cashier"`
	Source  string `json:"source"` // "cash" or a tender code
	Label   string `json:"label"`
	Amount  Money  `json:"amount"` // negative is short / under-settled
	State   string `json:"state"`
	Note    string `json:"note"`
	Status  string `json:"status"`
}

// CashierStats sums a cashier's drawer outcomes over the range.
type CashierStats struct {
	Cashier      string `json:"cashier"`
	Closes       int    `json:"closes"`
	Shorts       int    `json:"shorts"`
	Overs        int    `json:"overs"`
	TotalShort   Money  `json:"totalShort"`
	TotalOver    Money  `json:"totalOver"`
	Net          Money  `json:"net"`
	LargestShort Money  `json:"largestShort"`
	Flagged      bool   `json:"flagged"`
}

// VarianceLog is the variance register for a date range.
type VarianceLog struct {
	From          string          `json:"from"`
	To            string          `json:"to"`
	Threshold     int             `json:"threshold"`
	Entries       []VarianceEntry `json:"entries"`
	Cashiers      []CashierStats  `json:"cashiers"`
	NetCash       Money           `json:"netCash"`
	NetTenders    Money           `json:"netTenders"`
	Unexplained   int             `json:"unexplained"`
	ClosesInRange int             `json:"closesInRange"`
}

// Variances lists every difference between from and to inclusive, and flags
// any cashier short on threshold or more days in the range. A run of small
// shortages under one name is the classic sign of skimming; a single large
// one is usually a miscount.
func (b *Book) Variances(from, to string, threshold int) (VarianceLog, error) {
	if _, err := ParseDay(from); err != nil {
		return VarianceLog{}, err
	}
	if _, err := ParseDay(to); err != nil {
		return VarianceLog{}, err
	}
	if to < from {
		return VarianceLog{}, fmt.Errorf("the range ends on %s, before it starts on %s", to, from)
	}
	if threshold < 1 {
		threshold = 3
	}
	log := VarianceLog{From: from, To: to, Threshold: threshold, Entries: []VarianceEntry{}, Cashiers: []CashierStats{}}
	stats := map[string]*CashierStats{}
	for i := range b.Closes {
		c := &b.Closes[i]
		if c.Date < from || c.Date > to {
			continue
		}
		log.ClosesInRange++
		r := Reconcile(b.Settings, c, b.Previous(c.Date))
		name := nonEmpty(c.Cashier, "(unnamed)")
		if r.CashState != CashNotCounted {
			st := stats[name]
			if st == nil {
				st = &CashierStats{Cashier: name}
				stats[name] = st
			}
			st.Closes++
			st.Net += r.Variance
			switch r.CashState {
			case CashShort:
				st.Shorts++
				st.TotalShort += -r.Variance
				if -r.Variance > st.LargestShort {
					st.LargestShort = -r.Variance
				}
			case CashOver:
				st.Overs++
				st.TotalOver += r.Variance
			}
		}
		if r.Variance != 0 {
			log.NetCash += r.Variance
			log.Entries = append(log.Entries, VarianceEntry{Date: c.Date, Cashier: name, Source: CashTender, Label: "Cash drawer",
				Amount: r.Variance, State: r.CashState, Note: c.VarianceNote, Status: c.Status})
			if c.VarianceNote == "" && r.CashState != CashBalanced {
				log.Unexplained++
			}
		}
		for _, t := range r.Tenders {
			if t.State != TenderMismatch {
				continue
			}
			log.NetTenders += t.Diff
			log.Entries = append(log.Entries, VarianceEntry{Date: c.Date, Cashier: name, Source: t.Tender, Label: t.Label,
				Amount: t.Diff, State: t.State, Note: t.Note, Status: c.Status})
			if t.Note == "" {
				log.Unexplained++
			}
		}
	}
	for _, st := range stats {
		st.Flagged = st.Shorts >= threshold
		log.Cashiers = append(log.Cashiers, *st)
	}
	sort.Slice(log.Cashiers, func(i, j int) bool {
		if log.Cashiers[i].TotalShort != log.Cashiers[j].TotalShort {
			return log.Cashiers[i].TotalShort > log.Cashiers[j].TotalShort
		}
		return log.Cashiers[i].Cashier < log.Cashiers[j].Cashier
	})
	return log, nil
}
