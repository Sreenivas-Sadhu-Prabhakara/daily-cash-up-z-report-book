# Daily Cash-Up & Z-Report Book

A guided end-of-day close for cafes, restaurants, bars and QSR in India and the Philippines. It compares expected cash with counted cash and each tender with the POS total and the settlement statement. It keeps a variance log and prints a daily Z-report. Finalised days roll up into a monthly sales book for your GST or BIR records.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/), free and open-source tools for micro and small businesses. Explainer: <https://sreenivas-sadhu-prabhakara.github.io/daily-cash-up-z-report-book/>

## What it does

At day end the owner has a cash drawer, a UPI or GCash/Maya app, a card terminal and the Swiggy/Zomato or GrabFood/foodpanda dashboards. Shortages and skimming go unnoticed because nothing forces these to tie. This tool runs the close in five steps:

1. **POS end-of-day reading**: Z number, first and last invoice, voids, opening and closing accumulated grand total, gross sales, discounts, returns, and the tax summary by rate.
2. **Sales by tender**, as the POS reports them. Each non-cash tender's settlement or aggregator statement figure can be added when it arrives, even after the day is finalised.
3. **Cash in and out of the drawer**: paid-outs, which need a description, plus cash refunds, drops to the safe or bank, and paid-ins.
4. **Count the drawer** by denomination, plus loose coin, and choose the float to keep.
5. **Result**: expected cash = opening float + cash sales + paid-ins − paid-outs − refunds − drops, compared with the count. The screen also shows the variance, the amount to deposit, and every check.

**Checks.** The day **cannot be finalised** (errors) if any of these is true:
- tenders don't add up to net sales
- the drawer hasn't been counted
- the drawer is short or over beyond your tolerance with no explanation
- a statement differs from the POS with no note
- the float kept is more than the cash counted
- the accumulated grand total went down

**Warnings** appear on the Z-report:
- a tax line that isn't taxable × rate (within a rounding tolerance)
- taxable + tax not equal to net sales
- a gap or overlap in invoice numbers since the previous day (the missing numbers are named)
- a Z number that doesn't follow the last one
- an opening grand total or opening float that doesn't carry over
- a grand total that moved by something other than the day's sales

A finalised day is locked. Reopening it needs a reason, which is kept in the day's history.

**Books:**
- **Daily Z-report** to print or download as text, with cashier and manager sign-off lines.
- **Monthly sales book**: one row per *finalised* day, with invoice range, gross, discounts, net, taxable value and tax by class, and each tender, plus totals. Downloads as CSV. Drafts and days with no close are listed, not silently dropped.
- **Variance log**: every drawer and statement difference in a date range, with its explanation. Per-cashier totals; a cashier short on N or more days is flagged (N defaults to 3).

Tomorrow's draft is pre-filled from today: float left in the drawer, next Z number, next invoice number, opening grand total, cashier.

## Who it's for

Cafes, restaurants, bars and quick-service counters that use a POS or billing app but close the day on paper or not at all. One data file covers one outlet.

## The named rules it implements

| Rule | Instrument | What the tool does with it |
| --- | --- | --- |
| Registered person keeps a true and correct account of outward supplies and output tax | CGST Act 2017, s. 35 | Monthly sales book of finalised days by tax rate, exportable as CSV |
| Accounts retained until 72 months after the annual-return due date | CGST Act 2017, s. 36 | Finalised days are locked and kept in the data file; reopening is logged |
| Tax invoices carry a consecutive serial number | CGST Rules 2017, r. 46 | Invoice-sequence continuity check across days |
| Books of accounts must be kept | NIRC (Tax Code), s. 232 | Daily sales book rolled up by month |
| VAT invoicing; issuance of invoices | NIRC ss. 113, 237, as amended by the Ease of Paying Taxes Act (RA 11976) | Records the POS Z-reading's invoice range and accumulated grand total and checks they carry forward |
| Tax rates (GST 5% / 18% / nil; VAT 12% / exempt / zero-rated) | **check current rules** | Starting points only, editable per class in Settings |

No other rate, threshold or deadline is built in. Tolerances, floats, tenders, tax classes and denominations are all yours to set.

## Install and run

Go 1.25 or later. Standard library only.

```sh
go build -o daily-cash-up-z-report-book .
./daily-cash-up-z-report-book                    # India defaults, http://127.0.0.1:8080
./daily-cash-up-z-report-book -market PH         # Philippine defaults for a new book
./daily-cash-up-z-report-book -addr 127.0.0.1:8137 -data ~/cafe-book.json

gofmt -l . && go vet ./... && go test ./...
```

Layout: `main.go` (flags), `server.go` (stdlib `net/http` JSON API + embedded `web/`), `store.go` (one JSON file, atomic owner-only writes), `internal/cashup/` (pure logic and tests), `web/` (the interface), `docs/` (the Pages explainer).

Money is held as integer paise or centavos (`cashup.Money`) and travels as exact decimal strings. No float touches currency.

## Scope and accuracy

What it does **not** do, and the calls made:

- **No integrations.** It never talks to your POS, bank, UPI/GCash/Maya, card acquirer, aggregator, the GST portal or the BIR. You type the figures in. No outbound network calls of any kind.
- **Not a tax return or invoicing system.** It does not file GSTR-1/GSTR-3B or BIR returns, issue invoices, or replace your accountant's books. It does not split GST into CGST/SGST/IGST, compute SC/PWD discounts (see the [BIR receipt SC/PWD discount engine](https://sreenivas-sadhu-prabhakara.github.io/bir-receipt-sc-pwd-discount-engine/)), or handle tips or service-charge distribution.
- **Invoice numbers are numeric.** Enter only the numeric part of a prefixed series (`INV-001234` → `1234`). One invoice series per book.
- **One outlet per data file**, and one close per business day. Multiple shifts in a day are closed as one; per-shift drawers are not modelled.
- **The market is fixed once days exist.** Switching currency under recorded days would misread them, so start a new data file instead.
- **Grand-total basis is a setting.** POS machines differ on whether the accumulated grand total moves by gross or net sales. The default is gross; change it in Settings if yours accumulates net.
- **Defaults are starting points.** Denominations exclude the ₹2000 note (withdrawn from circulation in 2023; add it back if you still receive it). Tax rates are labelled *check current rules*.
- **Statements can be added after a day is finalised**, because settlements arrive later. Each one is logged in the day's history, and it does not reopen the day.
- Not legal, accounting or tax advice.

## Licence

MIT. See [LICENSE](LICENSE).
