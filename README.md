# Wedding & Event Budget + Vendor Payment Tracker

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/), free tools for micro and small businesses in India and the Philippines.

A single-binary, offline tool for event planners. It holds per-event budget lines mapped to vendors, each with a contracted amount and an advance, part-payment and balance schedule. From those it gives a payment calendar of what is due, client billing tracked against actual spend, and a live margin and cash view across every running event.

## What it does

- **Budget lines**: category, vendor, estimate (before a contract), contract amount, client price, and a schedule of dated instalments. Your fee or a package price goes on a *no-cost* line.
- **Payment calendar** across every event, closed ones included: overdue, due inside a 7–90 day window, later, and owed with no due date. Downloads as CSV and prints.
- **Client billing against spend**: bills to the client and payments from them. It shows billed, received, still owed, not yet billed, and vendor spend that is ahead of billing.
- **Margin and cash**: margin = client price − expected cost, *provisional* while any line is an estimate. Cash = received − paid out − tax withheld that you still owe the tax office. A portfolio view covers every running event, with totals per currency.
- **Append-only money log**: entries are never edited or deleted. A mistake is voided with a reason and recorded again. All totals are replayed from the log. Edits to a line's money are kept in the line's history.

## Who it's for

Wedding planners, event managers and banquet coordinators in India (₹) and the Philippines (₱) who run several events at once across many vendors.

## How it guards against a wrong or falsely reassuring answer

| Risk | What the tool does | Test |
| --- | --- | --- |
| Calendar says "nothing due" while money is owed | Unscheduled remainder of a contract, estimates with no dates, amounts beyond the window, closed events' balances and unpriced cost lines are all listed. An empty book says it is empty | `TestCalendarNeverHidesAnOpenAmount`, `TestMarginIsProvisionalWhileCostsAreEstimatesOrMissing` |
| Balance wrong after part payments, tax withheld, voids or late corrections | Earliest-due-first allocation. Withheld tax settles the vendor but is not cash. Voids stop counting. Totals do not depend on log order. A duplicate or overpayment is held for confirmation | `TestPaymentsSettleInstalmentsEarliestFirst`, `TestWithheldTaxSettlesTheVendorButIsNotCash`, `TestReplayOrderDoesNotChangeTotals`, `TestDuplicateAndOverpaymentNeedConfirming`, `TestEntriesAreAppendOnly` |
| Margin inflated by missing costs | Provisional while estimates remain. A cost line with no amount is flagged. An overrun counts what was paid | `TestMarginIsProvisionalWhileCostsAreEstimatesOrMissing`, `TestDuplicateAndOverpaymentNeedConfirming` |
| ₹ and ₱ added together | One currency per event, locked once amounts exist. Totals are per currency | `TestTotalsAreKeptPerCurrency` |
| Billing drift unseen | Spend ahead of billing, over-billing, client paying beyond billing, and funding from your own pocket are all stated as warnings | `TestBillingDriftIsShown` |
| A typed amount read as another number | A comma is accepted only as Indian or international thousands grouping; anything else is refused naming the input. At most 2 decimals. Integer paise/centavos | `TestParseAmountGroupings`, `TestRecordingFlowThroughTheAPI` |
| One vendor typed two ways | Names compared without case, spaces or punctuation. Look-alikes are shown on the event | `TestLookAlikeVendors` |
| A contract cut below what was paid | Warned on save, and recorded in the line history | `TestLineEditsAreTracedAndWarn` |

## The named rules it implements

**None.** This tool implements no statute, rate, threshold, form or deadline, and it prints none. No rule needed looking up, so no web source is cited. The arithmetic follows the tool's own conventions, listed here so you can judge them:

| Convention | Basis |
| --- | --- |
| Payments settle a line's instalments in due-date order, earliest first, then any part with no due date | This tool's own convention |
| An instalment is due on its due date and overdue from the next day | This tool's own convention |
| Expected cost of a line = contract amount if contracted, else estimate, or the amount actually settled if that is more | This tool's own convention |
| Margin % = margin ÷ total client price, to one decimal, rounded half away from zero; no percentage when no client price is entered | This tool's own convention |
| Tax withheld (TDS / EWT) is an amount you type; it is never computed | Rates and applicability are outside this tool's scope: check current rules with your accountant |
| Amounts are in minor units (1 rupee = 100 paise, 1 peso = 100 centavos) | Currency subdivision |

## Install and run

Go 1.25 or later, standard library only:

```sh
go build -o wedding-event-budget-vendor-payment .
./wedding-event-budget-vendor-payment                     # http://127.0.0.1:8080/
./wedding-event-budget-vendor-payment -addr 127.0.0.1:8139 -data ~/event-book.json
go test ./...
```

## Your data

Everything lives in one JSON file (default `./wedding-event-budget-vendor-payment-data.json`). It holds client names, vendor names and every amount. The file is created with permissions `0600`, so only your user account (and an administrator of the machine) can read it. Writes are atomic. An empty or damaged file is refused at start-up instead of being opened as a new book, and the error says to restore the backup. Nothing is sent anywhere: the server listens on loopback only and makes no outbound connection. Requests from another site's page are refused. The CSV export is named only by date, never by client.

There is no sync. The book lives on one machine, and separate devices cannot share it.

## Scope and accuracy

- It computes **no tax**: no GST, VAT, TDS or withholding rates. Choose per event whether amounts include or exclude GST/VAT, and keep every amount on that basis.
- It does not raise tax invoices or receipts, file anything, pay anyone or send reminders. A "bill to client" here is a note of an amount billed, not a tax invoice.
- Client bills have no due dates in this version, so the calendar covers money owed **to vendors** only. What the client owes is shown as a total per event.
- It knows only what you type. A vendor you have not added cannot fall due, and a wrong amount stays wrong until you void it.
- The worked example in `docs/index.html` is made up.

MIT licensed.
