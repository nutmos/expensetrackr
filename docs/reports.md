# Reports

[← Back to the README](../README.md) · [All docs](README.md)

Read-only summaries of your transactions and balances (issues #136, #160), on the
web page's **Reports** tab and in the API under `/api/reports`. Every amount
is exact (integer minor units summed with arbitrary precision) and reported
**per currency**, so a user with THB and SGD accounts sees one section for
each. The income & expense and assets & liabilities reports also have a
**combined** section with every currency converted into one (see
[All currencies combined](#all-currencies-combined)), and balance movement is
also [converted](#balance-movement) into the base currency. On the web page each of
their sections opens with its answer in large type: the net, or the net worth.

| Report | Web page | API |
|---|---|---|
| Income & expenses | `/reports/income-expense?from=YYYY-MM-DD&to=YYYY-MM-DD` | `GET /api/reports/income-expense?from=<date or RFC 3339>&to=<date or RFC 3339>[&tz=<zone>][&currency=<code>]` |
| Assets & liabilities | `/reports/assets-liabilities` | `GET /api/reports/assets-liabilities[?currency=<code>]` |
| Balance transactions | `/reports/balance-transactions?balance=<uid>[,<uid>…]&from=YYYY-MM-DD&to=YYYY-MM-DD` | `GET /api/reports/balance-transactions?balance_uid=<uid>&from=<date or RFC 3339>&to=<date or RFC 3339>[&tz=<zone>]` |
| Balance movement | `/reports/balance-movement?balance=<uid>[,<uid>…]&from=YYYY-MM-DD&to=YYYY-MM-DD[&interval=day\|week\|month]` | `GET /api/reports/balance-movement?balance_uid=<uid>[&from=…][&to=…][&tz=<zone>][&interval=auto\|day\|week\|month][&projected=true]` |
| Budgets | `/reports/budgets?month=YYYY-MM` | `GET /api/reports/budgets[?month=YYYY-MM][&tz=<zone>]` |
| Investments | `/reports/investment-summary[?balance=<uid>[,<uid>…]][&hidden=1]` | `GET /api/reports/investment-summary[?balance_uid=<uid>[,<uid>…]][&include_hidden=true][&currency=<code>][&tz=<zone>]` |

`GET /api/reports` lists the available reports (`id`, `name`, `description`,
`path`), so clients can discover new ones as they are added. `/reports`
opens the first one.

Reports count only what has happened: [planned
transactions](planned-transactions.md) are left out of every total until they
are posted, whatever their date. Two reports show them apart from the recorded
amounts: [budgets](#budgets) and the [projection](#projection) of balance
movement.

## Income & expenses

Sums the transactions spent in a time range. Which transactions count is the
same rule as the totals under the transaction list:

| Type | Counted as |
|---|---|
| `expense` | expense (a split expense: each split under its own category) |
| `income`, `return_on_investment` | income (a split income: each split under its own category) |
| `repay_debt` | its `interest_amount` + `fee_amount` count as **expense**, under its category (or no category); the principal is not counted |
| `asset_sale` | its `gain_loss` counts as **income** when positive (a gain) and as **expense** when negative (a loss), under its category (or no category); the principal is not counted |
| `transfer`, `asset_purchase`, `balance_adjustment`, `beginning_balance` | not counted (they move value between your balances, correct them or start them) |

`from` and `to` are optional, inclusive bounds on `spent_at` (RFC 3339 with
offset, like the transaction list filter); omit both for all time. A bad
value, or `to` earlier than `from`, is **400** with `fields`.

For each currency the response has `income`, `expense`, `net`
(income − expense, may be negative), the transaction counts, and both sides
broken down by category, largest first. A category used by both income and
returns on investment is one entry. Transactions saved before categories
were required are grouped under `category_uid: null` / `category_name: null`.
`amount_minor` is a **string** here, since a sum may exceed 64 bits. A split
transaction counts once in `income_count` / `expense_count`, but once in each
of its splits' categories in the category `count`.

```bash
curl -s -b jar 'http://127.0.0.1:8080/api/reports/income-expense?from=2026-11-01T00:00:00%2B07:00&to=2026-11-30T23:59:59%2B07:00'
```

```json
{
  "report": "income-expense",
  "from": "2026-11-01T00:00:00+07:00",
  "to": "2026-11-30T23:59:59+07:00",
  "currencies": [
    {
      "currency": "THB",
      "income": "74250.00", "expense": "28071.25", "net": "46178.75",
      "income_count": 3, "expense_count": 10,
      "income_by_category": [
        { "category_uid": "…", "category_name": "Salary", "amount": "65000.00", "amount_minor": "6500000", "count": 1 }
      ],
      "expense_by_category": [
        { "category_uid": "…", "category_name": "Rent", "amount": "18000.00", "amount_minor": "1800000", "count": 1 }
      ]
    }
  ]
}
```

On the web page the range is picked with **From** / **To** dates (whole days
in the device's time zone) or the **This month**, **Last month**, **This
year** and **All time** buttons (the one in use is highlighted); a change
applies at once. The range is kept in the URL (`?all=1` for all
time) so it can be bookmarked. With no range in the URL the page shows the
current month. Each currency gets an Income vs Expenses bar chart, the net,
and an "Expenses by category" and "Income by category" chart with each
category's share. Income is green and expenses are grey: red is kept for what
needs attention, such as an overspent budget.

## Assets & liabilities

Your balances as they are now; hidden balances are left out of every total
(so a hidden card's remaining debt does not count against net worth). Per
currency:

- `assets`: the sum of `payment_account` and `other_asset` balances;
- `liabilities`: the sum of `credit_card` and `other_liability` debts;
- `net`: assets − liabilities (net worth in that currency);
- `by_type`: the total and count per balance type present;
- `accounts`: every balance that is not hidden, with its `amount` (balance of an asset, debt of
  a liability), assets first then liabilities, each largest first.

Amounts may be negative: an overdrawn account (drawn in red), or a card in credit. `as_of`
is the server time of the report.

The web page draws an Assets vs Liabilities bar chart with the net worth,
then a "By account" chart (assets green, liabilities grey). Negative amounts
are drawn hatched and labelled "overdrawn" or "in credit".

## All currencies combined

Issue #245. The income & expense and assets & liabilities reports add up
every currency in one target currency:

- `currency` (query, optional): the target, an ISO 4217 code from
  `/api/currencies` (case-insensitive; **400** otherwise). Default: your
  **base currency** (`base_currency` in Settings / preferences, USD if never
  set).
- `combined`: the same shape as one entry of `currencies` (a
  `ReportCurrencyFlow` or `ReportCurrencyPosition`), in the target currency.
  In assets & liabilities, an account of another currency also has
  `original_currency` and `original_amount` (its own, unconverted amount);
  both are `null` everywhere else.
- `conversion`: `currency` (the target), `rates` (one
  [exchange rate](exchange-rates.md) per other currency, as
  `GET /api/exchange-rates` returns it) and `error`.

Rates come from Frankfurter (ECB reference rates) or, for currencies the
ECB does not publish, the currency-api ([rate sources](exchange-rates.md#rate-sources)),
through the same cache as cross-currency transfers.

- **Income & expenses** converts each day's amounts at **that day's rate**
  (`conversion.method`: `daily`): the day is the date part of `spent_at`, in
  the offset it was entered with, and the rate is the one a transfer on that
  day would use (the previous working day's on a weekend or holiday; the
  latest for today and later). So a month of travel spending is converted at
  the rates of the days it was spent, not at one rate for the whole range.
  `conversion.rates` lists every rate used, by currency and then date.
- **Assets & liabilities** are balances as of now, so they use the latest
  rates (`conversion.method`: `latest`, one rate per currency).

Each aggregated group (one currency, category and day, or one account) is
converted and rounded half away from zero to the target's minor units once,
then summed, so the combined categories and accounts add up to the combined
totals; the per-currency sections stay exact. How the dates' rates are
fetched (one time-series request per currency where possible) is in
[exchange-rates.md](exchange-rates.md#daily-rates-for-reports).

If any rate cannot be looked up (Frankfurter has no rate for the currency,
or is unreachable and the rate is not cached), `combined` is `null` and
`conversion.error` says which currencies are missing; the per-currency
sections are unaffected. Both `combined` and `conversion` are `null` when the
report has no data.

```json
"combined": { "currency": "THB", "income": "81807.50", "expense": "16242.25", "net": "65565.25", "…": "…" },
"conversion": {
  "currency": "THB",
  "method": "daily",
  "rates": [
    { "from": "USD", "to": "THB", "rate": "33.58", "date": "2026-11-03", "source": "frankfurter" },
    { "from": "USD", "to": "THB", "rate": "33.615", "date": "2026-11-28", "source": "frankfurter" },
    { "from": "VND", "to": "THB", "rate": "0.0013", "date": "2026-11-14", "source": "currency_api" }
  ],
  "error": null
}
```

On the web page the combined section, **All currencies · in <base
currency>**, comes first, with the rates used under it (a currency converted
at several daily rates is summarized as its range, the number of rates and
the dates they span); it is left out when the report has only one currency
and it is the base currency. Under it, each currency is one line with its
totals that opens to its own section; when the currencies can't be combined,
those sections are open.

## Balance transactions

A statement of one balance (issue #160): every transaction that moved it
(as `balance_uid` or `to_balance_uid`) with `spent_at` in the range, oldest
first. The API reports on hidden balances too, but the web page only offers
visible ones. `balance_uid` is required (400
when missing or not a UUID, 404 when it is not one of yours); `from` / `to`
work like the income & expense report.

Both **Balance transactions** and **Balance movement** refresh their pickers
when you open the report. **Select all** includes only visible balances.
If a saved link names a hidden or deleted balance, the page explains the
omission, even if the report then fails to load, and removes it from the
URL. It keeps any remaining selections or
selects the first visible balance. If none are visible, the page waits until
you add a balance or unhide one under **Balances** and reopen the report.
If the list fails to load, reload the page to retry the original link.

All amounts are in the **balance's** currency (a cross-currency transfer into
it counts its `to_amount`). For each transaction:

- `money_in` / `money_out` (one of them is set): what it did to the balance's
  value. For an asset, in = deposits, out = spending. For a liability, in
  lowers the debt (payments) and out raises it (charges). A debt repayment
  takes principal + interest + fees out of the paying account and puts only
  the principal into the liability.
- `amount_after`: the balance (asset) or debt (liability) right after it.
- `counterparty`: the other balance of a transfer, asset purchase, return on
  investment or debt repayment; `category_name` (for a split transaction,
  the names of its splits' categories, comma-separated), `note`, and the
  transaction's own `amount` / `currency` as recorded.

The report also has `opening_amount` and `closing_amount`, the totals
`money_in`, `money_out`, `net` and `count`, and the `balance` itself
(`uid`, `name`, `type`, `kind`, `currency`, `hidden` and its current
`amount`). The closing amount is worked back from the current amount minus
every change made after the range, and the opening amount from the closing
amount minus the range's net, so both are right even with later
transactions.

The balance's **beginning balance** is listed like any other transaction (it
is always the earliest one, before any transaction at the same time), so a
report over all time opens at 0 and its first row brings the balance to its
starting amount.

```bash
curl -s -b jar 'http://127.0.0.1:8080/api/reports/balance-transactions?balance_uid=<uid>&from=2026-11-01T00:00:00%2B07:00&to=2026-11-30T23:59:59%2B07:00'
```

On the web page, pick the balance and the range (same buttons as income &
expenses). Each statement shows its opening and closing amounts and totals;
its table of transactions is closed until you press **Show transactions**
(issue #508), and stays open while you change the filters. A printed or
exported statement always has the table. **Export PDF** opens the browser's print dialog; choose "Save as
PDF". The print stylesheet keeps only the statement (no navigation or
filters) and the suggested file name is "<balance> transactions <from> to
<to>". Dates on the page read "06 Oct 2026", in the filters too, whatever the
browser's locale; only the file name keeps YYYY-MM-DD, which sorts. The PDF is made by the browser, so names and notes in any script
(Thai included) print correctly without fonts on the server.

## Balance movement

Issue #246. How one balance moved over time, drawn as a **line graph**: the
balance (asset) or debt (liability) at the **end** of every day, week or month
of the range, in the balance's currency and converted into your base currency
(issue #381). The API reports on hidden balances
too, but the web page only offers visible ones.

- `balance_uid` (required): as for balance transactions (400 when missing or
  not a UUID, 404 when it is not one of yours).
- `from` / `to` (optional): inclusive bounds like the other reports. Without
  `from` the range starts on the day of the balance's first transaction (its
  beginning balance); without `to` it ends at the end of today.
- `tz` (optional): the zone days, weeks and months are counted in (default
  UTC, or the offset of an RFC 3339 `from` / `to` when `tz` is not set). The
  web page sends the device's zone.
- `interval` (optional): `day`, `week` (Monday to Sunday), `month`, or `auto`
  (the default): days up to 62 days, weeks up to two years, months beyond.
  The first and last periods are cut to the range (a range from a Wednesday
  starts with a five-day week). A range of more than 1000 periods is **400**
  (`fields.interval`).
- `currency` (optional): the currency of `converted`, as for
  [All currencies combined](#all-currencies-combined) (default: your base
  currency).
- `projected` (optional): `true` adds [`projection`](#projection). Anything
  but `true` or `false` is 400.

Each point has `date` and `end_date` (the period's first and last day),
`amount` (the balance or debt at the end of it), `money_in`, `money_out` and
`count` (transactions in it). The report also has the resolved `interval`,
`from` / `to` (the range as used, RFC 3339 in `tz`), `opening_amount`,
`closing_amount`, the totals `money_in`, `money_out`, `net`, `count`, the
`low` and `high` end-of-period amounts with their `date`, and the `balance`
(as in balance transactions). Amounts are worked back from the current
amount like the statement, so later transactions don't skew them.

`converted` holds the same amounts and `points` in `conversion.currency`, so
balances in different currencies can share one axis. Everything is converted
at the **latest** rate (`conversion.method`: `latest`), whatever its date: the
line moves only when money does, not when the exchange rate does, and today's
amount agrees with assets & liabilities. Each amount is rounded on its own;
`net` is the change between the converted opening and closing amounts, so it
may differ from `money_in` − `money_out` by a rounding. When the rate is
unavailable `converted` is `null` and `conversion.error` says why.

```bash
curl -s -b jar 'http://127.0.0.1:8080/api/reports/balance-movement?balance_uid=<uid>&from=2026-11-01&to=2026-11-08&tz=Asia/Bangkok&interval=week'
```

```json
{
  "report": "balance-movement", "interval": "week",
  "from": "2026-11-01T00:00:00+07:00", "to": "2026-11-08T23:59:59+07:00",
  "opening_amount": "9950.00", "closing_amount": "10250.00",
  "money_in": "1000.00", "money_out": "700.00", "net": "300.00", "count": 3,
  "low": { "amount": "9950.00", "date": "2026-11-01" },
  "high": { "amount": "10250.00", "date": "2026-11-08" },
  "points": [
    { "date": "2026-11-01", "end_date": "2026-11-01", "amount": "9950.00", "money_in": "0.00", "money_out": "0.00", "count": 0 },
    { "date": "2026-11-02", "end_date": "2026-11-08", "amount": "10250.00", "money_in": "1000.00", "money_out": "700.00", "count": 3 }
  ],
  "balance": { "uid": "…", "name": "Cash", "type": "payment_account", "kind": "asset", "currency": "THB", "hidden": false, "amount": "10140.00" },
  "converted": { "currency": "USD", "opening_amount": "296.01", "closing_amount": "304.94", "net": "8.93", "…": "…" },
  "conversion": { "currency": "USD", "method": "latest", "rates": [ { "from": "THB", "to": "USD", "rate": "0.02975", "…": "…" } ], "error": null }
}
```

On the web page, pick the balance, the range (same buttons as income &
expenses) and **Every** (Auto, Day, Week, Month); all are kept in the URL.
The summary shows the opening and closing amounts, the change, the lowest and
highest amounts and the transaction count, above the line graph (a debt is
drawn in amber). Amounts are in the base currency; a balance in another
currency also shows its own opening and closing amounts, and the rate is under
the table. Several balances share one summary, graph and table, a line each,
whatever their currencies. If a rate is missing, a note says so and amounts
stay in their own currencies, with a section per currency. The area under the line is filled only when the y-axis
includes zero; otherwise the fill would exaggerate the change. Hovering over (or tapping) the graph shows the period, its
amount and its money in / out; **Show as a table** lists every point.

In a range that ends after today, the line and the table stop at today, or at
the last transaction dated after it.

### Projection

Issue #409. With `projected=true` the report has a `projection`: where the
balance is heading with its [planned transactions](planned-transactions.md).
The rest of the report doesn't change, and without the parameter there is no
such key.

- `points`: from the period today is in (today in `tz`) to the end of the
  range, the same periods as the report's. `amount` is the recorded amount at the end of the
  period plus the effect of every planned transaction up to then; `count` is
  how many first count in it.
- A planned transaction whose date has passed counts from today, as it has not
  been posted. In a range that starts after today, the first point has
  everything planned before it.
- A posted transaction dated in the future is a recorded one, in both series.
- `low` and `high`: the lowest and highest projected amounts with their day.
  Unlike the report's own, they are **end-of-day** amounts whatever the
  interval: rent due before the salary of the same month shows, even by month.
  For a liability the amounts are its debt, so `low` is its least debt and
  `high` its worst day.
- `count`: the planned transactions counted.
- `converted`: `currency`, `low`, `high` and `points` in the report's
  `conversion.currency`, or `null` when the rate is unavailable.

It is `null` when the range ends before today.

```json
"projection": {
  "count": 2,
  "low": { "amount": "-245.00", "date": "2026-12-01" },
  "high": { "amount": "1755.00", "date": "2026-12-25" },
  "points": [ { "date": "2026-12-01", "end_date": "2026-12-31", "amount": "1755.00", "count": 2 } ],
  "converted": { "currency": "USD", "…": "…" }
}
```

The web page draws it as a dashed line with hollow dots that goes on from the
recorded one (a step where something is due today), adds a column to the table,
and says in words what the lowest projected balance is and when, or the highest
projected debt of a liability. A balance without planned transactions in the range looks
as if there were no projection.

## Budgets

Issue #250. Every expense category with a [monthly budget](categories.md#budgets),
by name, with what was spent in it in one calendar month.

- `month` (optional): `YYYY-MM`; default the current month in `tz`.
- `tz` (optional): IANA zone or UTC offset, as for the other reports; default
  UTC. The month runs from its first to its last instant in that zone. The web
  page sends the device's zone.
- Spending counts exactly like the expense side of
  [Income & expenses](#income--expenses): each split part under its own
  category, the interest and fees of debt repayments, losses on asset sales.
- Expenses in a currency other than the budget's are converted into it at the
  rate of the day they were spent on, like the combined income & expense
  section (so a month's budget and that month's combined report agree),
  rounded per currency and day; the rates are in `rates`.
  When a rate is unavailable (issue #277), the budget still counts everything
  else: `spent`, `remaining` and `percent` leave out that spending, which is
  listed per currency in `unconverted` (`currency`, `amount`, `amount_minor`),
  and `error` names the missing rate. `over_budget` is then a lower bound
  (true for sure; false may change once the rest is converted). The report's
  `conversion_error` states every missing rate once (e.g. `"no exchange rate
  to THB for SGD"`), or is `null`; the web page shows it once above the
  budgets, hatches the part of each affected bar that is unknown, and lists
  the uncounted amounts on the row.
- [Planned](planned-transactions.md#forecasts) expenses dated in the month,
  also those whose date has passed, are counted by the same rules in `planned`
  (issue #407). No other amount includes them: a planned expense moves from
  `planned` to `spent` when it is posted. A date in the future uses the latest
  rate. Planned amounts without a rate are listed in `planned_unconverted`;
  they don't set `error` or `conversion_error`.

Each entry has `category_uid`, `category_name`, `currency` (the budget's),
`budget`, `spent`, `remaining` (budget − spent, negative when over), their
`_minor` forms (strings), `percent` (whole percent of the budget, rounded
down, may exceed 100), `over_budget`, `count` (expense transactions; a split
counts once per part), `other_currencies` (the currencies converted, or to
be converted), `unconverted` and `error`. Planned expenses are in `planned`,
`planned_minor`, `planned_count` (counted like `count`) and
`planned_unconverted` (like `unconverted`). A user without budgets gets an empty `budgets` list.

```bash
curl -s -b jar 'http://127.0.0.1:8080/api/reports/budgets?month=2026-11&tz=Asia/Bangkok'
```

```json
{
  "report": "budgets", "month": "2026-11",
  "from": "2026-11-01T00:00:00+07:00", "to": "2026-11-30T23:59:59.999999999+07:00",
  "budgets": [
    { "category_uid": "…", "category_name": "Food", "currency": "THB",
      "budget": "8000.00", "budget_minor": "800000", "spent": "6250.50", "spent_minor": "625050",
      "remaining": "1749.50", "remaining_minor": "174950", "percent": 78, "over_budget": false,
      "count": 14, "other_currencies": ["USD"], "unconverted": [], "error": null,
      "planned": "1200.00", "planned_minor": "120000", "planned_count": 2, "planned_unconverted": [] }
  ],
  "rates": [ { "from": "USD", "to": "THB", "rate": "33.615", "date": "2026-11-28", "source": "frankfurter" } ],
  "conversion_error": null
}
```

The web page shows one bar per category, the most used budget first: green
below 80%, amber from 80% to 100%, red over budget, with the amount left (or
over). When a budget is overspent, a mark on every bar shows where the budget
ends and the bars run past it, up to twice the budget. The number of overspent
categories comes first, and the currency is named once when all share it.
Planned spending is a lighter part of the bar after spent, with its amount on
the row. When spent and planned together go over a budget that is not
overspent yet, the row says by how much, the number of such categories is
stated above the bars, and the bars run past the budget in the same way. A
budget without planned expenses shows nothing about them.
**← Previous**, **This month** and **Next →** move between months; the month is
kept in the URL.

## Investments

Issue #497. The overall return of each `other_asset` over its whole life. How
every figure is worked out, with an example and the reasons, is in
[investment-summary.md](investment-summary.md); in short:

- `total_return` = `income` (returns on investment) + `sale_result` (gains and
  losses of sales) + `value_change` (manual balance edits). It also equals
  `value` + `taken_out` + `income` − `invested`.
- `return_percent` = `total_return` ÷ `invested`. It ignores how long the money
  was invested, and is `null` when nothing was put in.
- An asset that is hidden and was sold with **Entire asset sale**, and not bought
  again since, is `sold`: its value is 0, whatever its balance says.

Parameters, all optional:

- `balance_uid`: one or more uids separated by commas, hidden ones included. **400**
  for a balance that is not an `other_asset`, **404** for one that is not yours.
  Default: every asset that is not hidden.
- `include_hidden` (`true` or `false`): also report hidden assets when `balance_uid`
  is not given. Otherwise `hidden_count` says how many were left out.
- `currency`: as for [All currencies combined](#all-currencies-combined).
- `tz`: decides which day is today for exchange rates (default UTC).

`assets` has the figures of each asset in its own currency, `currencies` those of
each currency together, and `combined` all of them in `conversion.currency`. A return
paid in another currency is converted at the rate of its day (`income_rates`);
`combined` and each asset's `converted` use the latest rates. When a rate is missing,
only the figures that need it are `null`, and the asset's `error` or
`conversion.error` says why.

```bash
curl -s -b jar 'http://127.0.0.1:8080/api/reports/investment-summary?tz=Asia/Bangkok'
```

## Adding a report type

1. `pkg/report`: add an `Info` to `Catalog` and a `Build…` function (no I/O).
2. `pkg/store`: add the query it needs, if any.
3. `pkg/api/reports.go`: register `GET /api/reports/<id>`.
4. `pkg/apidoc/openapi.yaml`: document the path and response schema, and add
   the schema to `TestOpenAPIResponseShapes`.
5. `pkg/web/src/pages/reports/`: add a module for it, list it in `REPORTS`
   (`index.ts`), and add its `#report-<id>` block to `index.html`. The page
   route `/reports/<id>` is served for every id in `Catalog`.
