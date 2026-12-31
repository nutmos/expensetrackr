# Investment summary (design)

[← Back to the README](../README.md) · [All docs](README.md)

> **Status: built.** This is the design of the Investments report, issue
> [#497](https://github.com/nutmos/expensetrackr/issues/497), and how its
> figures are worked out. How to use it is in [reports.md](reports.md#investments).

## Summary

- A sixth report, **Investments** (`investment-summary`), answers "how much
  has this asset made or lost me in total?" for each `other_asset`, per
  currency and in the base currency.
- **Total return = income + sale results + value changes**, over the whole
  life of the asset, as an amount and as a percentage of the money put in.
- Everything it needs is already recorded, so there is **no migration** and no
  new transaction field.
- The user picks which assets to include. Sold and hidden ones are left out
  unless asked for.

## Today

The parts of an asset's return are recorded but never put together:

| Part | Recorded as | Shown today |
|---|---|---|
| Dividends, interest | `return_on_investment` linked to the asset | As income, mixed with every other income |
| Profit or loss when selling | `gain_loss` of an `asset_sale` | As income or expense, by category and not by asset |
| Change in market value | `balance_adjustment`, when the user edits the asset's balance | Only as a step in balance movement |

## Decisions

| Question | Decision | Why |
|---|---|---|
| Which balances are reported? | `other_asset` only | It is the only type that purchases, sales and returns on investment can link to |
| An `other_asset` can be a laptop or a car. How are those kept out? | The user picks the assets; the choice is in the URL. The default is all visible ones | A new "investment" flag needs a migration, form changes and a decision for every existing asset. It can be added later without changing the formula |
| Which period? | The asset's whole life | The issue asks for the overall return. A return for one period needs the asset's value at its start and end, and is a separate calculation (see [Later](#later)) |
| Is a manual balance edit a return? | Yes, as **value change** | Editing the balance is the only way to record a new market price. The report shows it apart from the rest, so a correction can be recognized |
| How is the percentage calculated? | Total return ÷ money put in | Simple to check by hand. It ignores how long the money was invested, and the page says so |
| Which exchange rates? | A return paid in another currency: the rate of its day. The base currency totals: the latest rate for everything | The first is what the money was worth when received. The second keeps exchange rate moves out of the return, as in balance movement |
| Planned transactions? | Not counted | As in every other total |

## Calculation

All amounts are in the asset's currency, from its **posted** transactions.

| Figure | API field | Made of |
|---|---|---|
| Money put in | `invested` | Beginning balance (negative when its direction is `decrease`) + `asset_purchase` into it + transfers into it (`to_amount` when cross-currency) |
| Current value | `value` | The asset's balance; 0 when it is [sold](#sold-assets) |
| Money taken out | `taken_out` | Sale proceeds (`amount + gain_loss`) + transfers out of it |
| Income | `income` | `return_on_investment` linked to it, converted when paid in another currency |
| Sale results | `sale_result` | `gain_loss` of its sales |
| Value changes | `value_change` | Its `balance_adjustment`s, `increase` − `decrease`, less the amount [written off](#sold-assets) |
| **Total return** | `total_return` | `income + sale_result + value_change` |
| **Return %** | `return_percent` | `total_return ÷ invested × 100`, two decimals, half away from zero; `null` when `invested` is 0 or less |

The same total comes from the money that went in and out, which is the check
the tests use on every example:

```
total_return = value + taken_out + income − invested
```

`value_change` is not called "unrealized": after part of an asset is sold, some
of an earlier value change has been received in cash, and the data does not say
how much.

### Example

A fund in THB: 10,000 bought and 2,000 transferred in; dividends of 300 THB and
10 USD (335 THB at that day's rate); its value edited up by 1,500; part of it
sold with a principal of 4,000 and a gain of 600.

| Invested | Value | Taken out | Income | Sale results | Value changes | Total return | Return % |
|---|---|---|---|---|---|---|---|
| 12,000 | 9,500 | 4,600 | 635 | 600 | 1,500 | **2,735** | **22.79%** |

Check: 9,500 + 4,600 + 635 − 12,000 = 2,735.

### Sold assets

An asset is **sold** when it is hidden and has a posted `asset_sale` with
`entire_asset_sale`, with no purchase or transfer into it dated after that sale.
Showing the asset again, or buying it again, makes it an ordinary asset again.
For a purchase at the same time as the sale, the one recorded last comes last, as in
the transaction list. A manual balance edit after the sale does not count as buying it
again.

The server does not require such a sale to bring the balance to 0. For example,
an asset bought for 500 and edited up to 600 can be sold with a principal of 500
and a gain of 100. That leaves a balance of 100 on an asset that no longer exists,
and adding the edit and the gain would count the same 100 twice. So a sold asset has
a `value` of 0 and what is left on its balance is **written off** from
`value_change`: here 100 − 100 = 0, and the total return is the correct 100.

### Totals

- **Per currency:** the sum of the selected assets in that currency. The
  percentage is worked out from the sums, not averaged.
- **Transfers between two selected assets** (switching from one fund to another)
  are left out of `invested` and `taken_out` in the totals, because no new money
  was put in. Each asset still counts them in its own figures. A transfer between
  assets in different currencies is left out of the base currency total only: for
  each of the two currencies it is money in or out.
- **Base currency:** each asset's figures are converted at the latest rate and
  rounded once, then summed. `total_return` is the sum of the three converted
  parts, so those always add up. The check above may
  differ by a rounding, or by more after a transfer between assets in different
  currencies, whose two sides need not match at the latest rate.

### What the figures depend on

- **An asset created with a balance of 0 and then edited to its value** shows all
  of that value as a return, with no percentage. The fix is to edit its
  beginning balance. The page explains this next to the missing percentage.
- **A starting balance** counts as money put in, so the return runs from the day
  the asset was added, not from the original purchase before that.
- **Income paid straight into an asset** could be recorded until November 2026
  (issue #120). It raised the asset's value, so it counts as a value change. If it
  was new money and not a return, change that transaction into a transfer.
- **Money put in twice counts twice.** Selling an asset and buying it again with
  the proceeds adds to `invested`, so the percentage is lower than on the money
  that was at stake at any one time.
- **Purchase fees** count only if they are part of the purchase amount.

## API

`GET /api/reports/investment-summary`

| Parameter | Meaning |
|---|---|
| `balance_uid` | Optional, one or more uids separated by commas. Omitted: every visible `other_asset`. A named asset is reported even when hidden |
| `include_hidden` | `true` adds hidden assets when `balance_uid` is omitted. Default `false` |
| `currency` | Currency of `combined`, as in the other reports. Default: the base currency |
| `tz` | The zone that decides which day is today for exchange rates. Default UTC |

Errors: **400** with `fields` for a value that is not a uid, a balance that is
not an `other_asset`, or a bad `include_hidden`, `currency` or `tz`; **404** for a
balance that does not exist or belongs to someone else.

```json
{
  "report": "investment-summary",
  "as_of": "2026-12-31T13:00:00Z",
  "assets": [
    {
      "balance": { "uid": "…", "name": "Global fund", "type": "other_asset", "kind": "asset",
                   "currency": "THB", "hidden": false, "amount": "9500.00" },
      "sold": false,
      "invested": "12000.00", "value": "9500.00", "taken_out": "4600.00",
      "income": "635.00", "sale_result": "600.00", "value_change": "1500.00",
      "total_return": "2735.00", "return_percent": "22.79",
      "income_by_currency": [ { "currency": "THB", "amount": "300.00", "count": 1 },
                              { "currency": "USD", "amount": "10.00", "count": 1 } ],
      "converted": { "invested": "358.21", "total_return": "81.65", "…": "…" },
      "error": null
    }
  ],
  "hidden_count": 2,
  "currencies": [ { "currency": "THB", "count": 1, "invested": "12000.00", "…": "…" } ],
  "combined": { "currency": "USD", "count": 1, "…": "…" },
  "conversion": { "currency": "USD", "method": "latest", "rates": [ "…" ], "error": null },
  "income_rates": [ { "from": "USD", "to": "THB", "rate": "33.5", "date": "2026-11-03", "source": "frankfurter" } ]
}
```

- `assets` are ordered by name. `hidden_count` is how many hidden assets were left
  out; 0 when `balance_uid` is given.
- `converted` is an asset's figures in `conversion.currency`, so that assets in
  different currencies can be compared; `null` when a rate is missing.
- **Missing rate for a return in another currency:** that asset's `income`,
  `total_return` and `return_percent` are `null` and its `error` says why. The same
  three are `null` in its currency's totals, and `combined` is `null`. The other
  figures and `income_by_currency` are still there.
- **Missing rate to the base currency:** `combined` and every `converted` are `null`, and
  `conversion.error` says why.
- No assets: empty lists, and `combined` and `conversion` are `null`.

## Implementation

- **`pkg/report/investment.go`**, no I/O: `BuildInvestmentSummary` takes the
  balances, the grouped sums and the rates. Exact integers throughout, with rows of
  different stored scales brought to one scale before they are added.
- **`pkg/store/reports.go`**: `SumInvestmentFlows` returns sums grouped by asset, type,
  direction, currency, scale and, for returns, day; for transfers also by the other
  balance. One query for all assets, so the number of requests to the database does
  not grow with them. It reads both sides (`balance_uid` and `to_balance_uid`), which
  are already indexed, for the user's posted transactions only.
- **`pkg/api/reports.go`**: reuses `reportCurrency`, `reportRates` (latest) and
  `dayRates` (once per asset currency that has returns in other currencies).

## Web page

`/reports/investment-summary?balance=<uid>[,<uid>…][&hidden=1]`, a tab named
**Investments**.

1. **Filters:** the asset picker (`other_asset` only, all selected at first) and
   **Include sold and hidden assets**, off by default. When it is off and there are
   some, a line says how many were left out.
2. **Answer first:** the total return in large type with its sign, colour and
   percentage, in the base currency; then money put in, current value and money
   taken out.
3. **Where it came from:** income, sale results and value changes, which add up to
   the total.
4. **By asset:** a bar per asset with its total return (in the base
   currency, from `converted`), then a table with every
   figure. A sold asset has a *sold* badge. Each name links to `/balances/<uid>`,
   where the transactions behind the figures are.
5. **How to read it:** the formula, that the percentage ignores time, and that
   manual balance edits count as value changes.

Gains and losses are told apart by sign and not only by colour. On a phone each
asset is a block of labelled figures and the page does not scroll sideways. Empty
states: no `other_asset` yet (how to add one), and none selected.

## MCP and agent skills

A read-only tool, `get_investment_summary`, over the same endpoint, with
`balance_uid`, `include_hidden` and `currency`. The agent skills document it too.

## Work breakdown

Each step can be merged alone; a merge to `main` deploys.

| # | Part | Depends on |
|---|---|---|
| 1 | Reports: calculate the return of each asset (`pkg/report`) | |
| 2 | Store: sum the transactions behind each asset's return | 1 |
| 3 | API: `GET /api/reports/investment-summary`, OpenAPI and docs | 1, 2 |
| 4 | Web: the Investments report, with Playwright tests | 3 |
| 5 | MCP and agent skills | 3 |

## Later

Not part of #497:

- The return over a chosen period, and a yearly rate that takes time into account
  (XIRR).
- Units and prices per unit, and market prices fetched automatically.
- An "investment" flag on a balance, if picking assets proves tedious.
- A return that includes exchange rate moves.
