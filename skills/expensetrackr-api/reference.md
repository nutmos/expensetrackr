# expensetrackr API reference (for agents)

Companion to [SKILL.md](SKILL.md). The examples assume the `BASE` / `JAR`
setup, the login and the `balance_uid` / `category_uid` helpers from
SKILL.md ("Step 1"), plus `curl` and `jq`. The authoritative
spec is `GET $BASE/api/openapi.yaml` (public; also `/api/openapi.json`,
Swagger UI at `/swagger/`), hand-written in `pkg/apidoc/openapi.yaml`.

Contents: [Server](#server) · [Auth](#auth) · [Conventions](#conventions) ·
[Balances](#balances) · [Categories](#categories) ·
[Transactions](#transactions) · [Currencies](#currencies) ·
[Exchange rates](#exchange-rates) · [Reports](#reports) · [Versions](#versions-etag--if-match) ·
[Error bodies](#error-bodies) · [Helper script](#helper-script-scriptsetrsh)

## Server

- Default base URL `http://127.0.0.1:8080` (server flag `-addr` /
  `EXPENSE_ADDR`). Point agents elsewhere with `EXPENSETRACKR_URL`.
- `GET /api/healthz` → `{"status":"ok"}` (no login) to check it is up.
- `GET /api/readyz` → `{"status":"ok","commit":"…"}` (no login), 503 when the
  database doesn't answer; `commit` is the build's git hash or `unknown`.
- Data (transactions, balances, categories) is **per user**: each account
  only sees and edits its own rows.

## Auth

| call | body | result |
|---|---|---|
| `POST /api/auth/login` | `{"username","password"}` | 200 user + `Set-Cookie: session=…` (HttpOnly, SameSite=Lax, 30-day sliding expiry). 401 `invalid_credentials`; 429 `throttled` after 5 failures (username + IP) within 15 min, locked 5 min, `Retry-After` |
| `GET /api/auth/me` | – | 200 user (`uid, username, display_name, …`); 401 `unauthenticated` / `setup_required` |
| `POST /api/auth/logout` | none | 204, session deleted, cookie cleared |
| `POST /api/auth/register` | `{"username","password","display_name"?}` | first run only (or when logged in): 201. Not for agents unless asked |
| `PUT /api/auth/password` | `{"current_password","new_password"}` | 204; logs out other sessions. Not for agents unless asked |

```bash
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/auth/me" | jq '{username, display_name}'
```

Public without a session: login, register, logout, healthz, readyz, the
OpenAPI documents. Everything else is 401 without a valid cookie.

CSRF guard (POST/PUT/DELETE/PATCH on `/api/*`), in this order:

1. `Sec-Fetch-Site`, if present, must be `same-origin` or `none` → else 403
   `{"error":"cross-site request rejected","code":"csrf"}`.
2. `Origin`, if present, must have host:port equal to the request's `Host`
   (`null` rejected) → else 403 `{"error":"cross-origin request rejected","code":"csrf"}`.
3. A request with a body must be `Content-Type: application/json` (charset
   parameter allowed) → else 415.

curl, Python `requests` and similar send neither header, so they pass. A
browser-like client that adds `Origin` must use the same host spelling as the
URL (`http://127.0.0.1:8080` ≠ `http://localhost:8080`).

Every response also carries `X-Content-Type-Options: nosniff`,
`X-Frame-Options: DENY`, `Referrer-Policy: same-origin` and a
`Content-Security-Policy` (`default-src 'self'`, no framing). They only
matter to browsers; API clients can ignore them.

## Conventions

- **uids**: lowercase UUID (v7 for new records, v4 for older ones; treat as
  opaque), server-assigned. Path uids that are not
  UUID-shaped are 400; unknown ones 404. A `uid` in a POST/PUT body is ignored.
- **Amounts**: send decimal strings. Responses carry the decimal string and
  integer minor units (`amount` + `amount_minor`, `balance` + `balance_minor`, …).
  Decimals per currency come from ISO 4217 (`GET /api/currencies`, `scale`):
  more decimals than allowed is 422, never rounded; trailing zeros are fine.
- **Times**: `spent_at` RFC 3339 with offset, stored to the second with the
  offset as entered. `created_at` / `updated_at` are UTC; `updated_at` is
  `null` until edited.
- **Writes**: unknown fields → 400 (`unknown field "amount_minor"`), so send
  only input fields. PUT is a full replace; there is no PATCH for
  transactions, balances or categories (404).

## Balances

Response fields: `uid, name, type, kind (asset|liability), currency,
description, balance, balance_minor, debt, debt_minor, limit, limit_minor,
available, available_minor, over_limit, created_at, updated_at, version`.
Fields a type doesn't use are `null`.

| type | input amounts | notes |
|---|---|---|
| `payment_account` | `balance` (may be ≤ 0) | can pay expenses, receive income |
| `other_asset` | `balance` | receives asset purchases and transfers; linked (not moved) by returns on investment |
| `credit_card` | `debt`, `limit` (≥ 0) | can pay expenses; can receive income (cash rebate / credit, debt −= amount); `available = limit − debt`, `over_limit` |
| `other_liability` | `debt`, `limit` | loans; only transfers in/out (not income) |

```bash
# List (grouped by type, then name) + per-currency totals
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/balances" | jq '.totals'
# Only accounts that can pay an expense
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/balances?payable=1" | jq -r '.balances[].name'
# Only one type
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/balances?type=credit_card" | jq -r '.balances[] | "\(.name) \(.debt)/\(.limit) \(.currency)"'
```

`totals[]`: `{currency, assets, liabilities, net, credit_limit, available_credit}`
(no cross-currency conversion). `payable` and `type` can't be combined (400).

Create (only when the user asks for a new account). Names may repeat; if
the user already has a balance with that name, say so and check they want a
second one:

```bash
curl -sS -b "$JAR" -c "$JAR" -X POST "$BASE/api/balances" -H 'Content-Type: application/json' \
  -d '{"name":"Savings","type":"other_asset","currency":"THB","balance":"0","description":"Emergency fund"}' \
  | jq '{uid, name, type, balance, version}'
SAVINGS_UID=$(balance_uid Savings)
```

Edit (manual override; `type` is required and must stay the same, 422
otherwise). A change of `balance` / `debt` records a `balance_adjustment`
transaction with the difference; limit-only or description changes record
nothing:

```bash
B=$(curl -sS -b "$JAR" -c "$JAR" "$BASE/api/balances/$SAVINGS_UID")
echo "$B" | jq '{name, type, currency, description, balance, debt, limit}
                | with_entries(select(.value != null)) | .balance = "2500"' \
  | curl -sS -b "$JAR" -c "$JAR" -X PUT "$BASE/api/balances/$SAVINGS_UID" \
      -H 'Content-Type: application/json' -H "If-Match: \"$(echo "$B" | jq .version)\"" \
      --data-binary @- \
  | jq '{name, balance, version}'
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/transactions?type=balance_adjustment&limit=1" \
  | jq '.transactions[0] | {type, amount, adjustment_direction, account, note}'
```

Changing `currency` is 409 `balance_in_use` while any transaction references
the balance. `DELETE /api/balances/{uid}` (optional `If-Match`) → 200
`{"deleted_transactions":n}`: it **also deletes every transaction on that
balance** and reverses their effect on the other balances, so confirm first.
To retire an account but keep its history, hide it instead:
`POST /api/balances/{uid}/hide` (and `/unhide`); hidden balances are left out
of `GET /api/balances` unless `?include_hidden=true`.

## Categories

Per logged-in user. Fields: `uid, name (≤ 100), type (expense|income),
description (≤ 1000), created_at, updated_at`. Names unique per type,
case-insensitively (409). Max 500 per user. **Not versioned**: PUT needs no
`If-Match`.

```bash
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/categories?type=income" | jq -r '.categories[].name'
curl -sS -b "$JAR" -c "$JAR" -X POST "$BASE/api/categories" -H 'Content-Type: application/json' \
  -d '{"name":"Transport","type":"expense","description":"Taxi, BTS, fuel"}' | jq '{uid, name, type}'
TRANSPORT_UID=$(category_uid Transport expense)
# Rename (full replace: omitted description is cleared)
curl -sS -b "$JAR" -c "$JAR" -X PUT "$BASE/api/categories/$TRANSPORT_UID" -H 'Content-Type: application/json' \
  -d '{"name":"Travel","type":"expense","description":"Taxi, BTS, fuel"}' | jq '{name, updated_at}'
curl -sS -b "$JAR" -c "$JAR" -o /dev/null -w '%{http_code}\n' -X DELETE "$BASE/api/categories/$TRANSPORT_UID"   # 204
```

An expense category may have a monthly `budget` (with `budget_currency`,
default the user's base currency); a PUT without `budget` removes it.
`GET /api/reports/budgets?month=YYYY-MM` returns spent / remaining / percent per
budgeted category, and apart from them `planned`: the month's planned expenses.

DELETE or a type change of a category used by any transaction is 409; clear
or change `category_uid` on those transactions first (ask the user).

## Transactions

Response fields: `uid, type, amount, amount_minor, currency, balance_uid,
account (source name snapshot), to_balance_uid, to_account, category_uid,
spent_at, note, created_at, updated_at, version, status, auto_post, adjusts_balances,
adjustment_direction, to_amount, to_amount_minor, to_currency,
exchange_rate, rate_source, rate_date, import_ref, foreign_amount,
foreign_amount_minor, foreign_currency, interest_amount, interest_amount_minor,
fee_amount, fee_amount_minor, close_account, gain_loss, gain_loss_minor, entire_asset_sale,
splits, conversion_rates`.

`splits` (expense and income only; `null` otherwise) are the parts of a split
transaction: `[{amount, amount_minor, category_uid, note}, …]`, 2 to 50.
`amount` is their sum and `category_uid` is `null`; reports count each split
under its category, and `?category_uid=` matches any split's category.

`foreign_amount` / `foreign_currency` (optional; expense, income,
asset_purchase, return_on_investment) record the amount in another currency
for reference only: balances and totals never use them. Sent together;
`foreign_currency` ≠ `currency`; `null` when not recorded.

`conversion_rates` is computed on every response and never stored. For a
cross-currency transfer it is both directions of the effective rate, from
the transaction's own amounts: `[{"from":"THB","to":"SGD","rate":"0.0397"},
{"from":"SGD","to":"THB","rate":"25.18891688"}]` (item 0 = `currency` →
`to_currency` = `to_amount / amount`; item 1 the inverse; decimal strings,
≤ 10 significant digits). `null` for same-currency transfers and all other
types. It is read-only: never send it back (400 unknown field).

**Input fields** (POST and PUT): `type, amount, currency, balance_uid,
to_balance_uid, category_uid, spent_at, note, to_amount, to_currency, import_ref,
foreign_amount, foreign_currency, interest_amount, fee_amount, gain_loss,
entire_asset_sale, close_account, splits, status, auto_post` (+ optional `version` instead of `If-Match` on PUT). `import_ref` (≤ 200 chars) is
unique per balance: 409 `duplicate_import_ref` on POST/PUT. On PUT, omitting it keeps it
and `""` clears it.

`status` is `posted` (default) or `planned`: not happened yet, so no balance
moves until it is posted (confirm it, or PUT `"status":"posted"`). `auto_post` (default `true`)
says whether the server posts it on its date. On PUT, omitting either keeps it.
The list shows posted only; use `?status=planned` or `?status=all`. Not allowed
as `planned`: balance adjustments and beginning balances (422).

### Bulk: `POST /api/transactions/bulk`

`{"transactions":[...≤500 items...], "atomic":true, "dry_run":false}` →
`{created, skipped, failed, valid, dry_run, atomic, written, results:[{index, status
(created|skipped|failed|valid), transaction | existing_uid | error{message,code,fields}}], balances:[...]}`.
201 atomic success; 200 dry run / partial / all skipped; 422 (503/502 for FX outage)
atomic failure with nothing written; 413 over 500 items. See docs/bulk-import.md.

Balance effects (automatic):

| type | source (`balance_uid`) | destination (`to_balance_uid`) |
|---|---|---|
| expense | asset −amount / card debt +amount | – |
| income | asset +amount / card debt −amount | – |
| transfer | asset −amount / liability debt +amount | asset +to_amount / liability debt −to_amount (card payment, loan repayment) |
| asset_purchase | like expense | `other_asset` +amount (same currency required) |
| return_on_investment | like income (account +amount / card debt −amount) | linked `other_asset`: unchanged (any currency) |
| asset_sale | like income, by the proceeds: account +(amount + gain_loss) / card debt −(amount + gain_loss) | sold `other_asset` −amount (the principal; same currency required); hidden when `entire_asset_sale` |
| repay_debt | `payment_account` −(amount + interest_amount + fee_amount) | `credit_card` / `other_liability` debt −amount (the principal; same currency required); hidden when `close_account` |
| balance_adjustment | any balance: `increase` raises an asset's balance / a liability's debt by amount, `decrease` lowers it (server-created record of a manual edit; applied only when the adjustment is edited or deleted) | – |
| beginning_balance | its balance: like balance_adjustment from 0 (`decrease` = started below zero; amount may be 0). Server-created with each balance; applied only when edited; never deleted | – |

`adjusts_balances` is `false` for rows created before automatic balances
existed; editing/deleting those doesn't move balances.

### List: `GET /api/transactions`

| param | meaning |
|---|---|
| `from`, `to` | Inclusive. A date `YYYY-MM-DD` covers the whole day in `tz`; an RFC 3339 date-time with offset is an exact instant (encode `+` as `%2B`; a raw `+` also works) |
| `tz` | Time zone for date-only `from`/`to`: IANA name (`Asia/Bangkok`) or offset (`+07:00`); default UTC |
| `type` | `expense`, `income`, `transfer`, `asset_purchase`, `return_on_investment`, `asset_sale`, `repay_debt`, `balance_adjustment`, `beginning_balance` |
| `category_uid` | one category |
| `balance_uid` | transactions from or to one balance |
| `status` | `posted` (default), `planned` or `all` |
| `q` | search words (≤ 10 words, ≤ 200 chars, case-insensitive); every word must appear in the note, a balance name, the category name, `import_ref`, the type or a currency code; a number (`120.50`) also matches the amount exactly |
| `limit` | 1–5000, default 500 |
| `cursor` | `next_cursor` of the previous page |

Newest first by `spent_at` instant. Response
`{"transactions":[…],"count":n,"next_cursor":…}` (`null` on the last page).
Invalid params → 400 with `fields`.

```bash
# Spending per currency in October (expenses only)
curl -sS -b "$JAR" -c "$JAR" \
  "$BASE/api/transactions?type=expense&from=2026-10-01&to=2026-10-31&tz=Asia/Singapore" \
  | jq 'reduce .transactions[] as $t ({}; .[$t.currency] += $t.amount_minor)'
# → minor units, e.g. {"THB":12050} = 120.50 THB (divide by 10^scale)

# Spending by category name
CATS=$(curl -sS -b "$JAR" -c "$JAR" "$BASE/api/categories")
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/transactions?type=expense" \
  | jq --argjson cats "$CATS" '($cats.categories | map({(.uid): .name}) | add // {}) as $n
       | [.transactions[] | {cat: ($n[.category_uid // ""] // "(none)"), currency, amount_minor}]
       | group_by(.cat, .currency) | map({category: .[0].cat, currency: .[0].currency, minor: (map(.amount_minor) | add)})'
```

### Get one: `GET /api/transactions/{uid}` → 200 + `ETag`

### Replace: `PUT /api/transactions/{uid}`

Same body rules as POST, plus the version (SKILL.md "Edit"). Notes:

- Omitted optional fields are cleared: `note`, `to_balance_uid`,
  `interest_amount`, `fee_amount`, `gain_loss`; `entire_asset_sale` and
  `close_account` become false (a balance they hid stays hidden). Always send `category_uid` (required
  except on transfers, repay_debt and asset_sale; on repay_debt only with
  interest/fees, on asset_sale only with a gain_loss). Omitted `type` means
  `expense`, so always send `type`.
- Changing `type` away from transfer/asset_purchase/return_on_investment/asset_sale/repay_debt: drop `to_balance_uid`;
  to expense/income: replace `category_uid` with one of the new type; to a
  transfer or repay_debt: drop it.
- Cross-currency transfer: omitting `to_amount` keeps the stored conversion if
  amount, currency, both balances and the `spent_at` date are unchanged;
  otherwise the rate is fetched again. Sending `to_amount` makes it manual.
  Only send back `to_amount` when `rate_source` was `manual`.
- The old balance effect is reversed and the new one applied atomically.
- **Balance adjustment:** `type` omitted or `balance_adjustment` (it cannot
  change), `adjustment_direction` (`increase`/`decrease`) required,
  `balance_uid` may be any balance; no `category_uid`, `to_balance_uid`,
  `to_amount`, foreign amount or `import_ref` (422). `adjustment_direction`
  on any other type is 422.
- **Beginning balance:** the same, except `type` omitted or
  `beginning_balance`, `balance_uid` must stay the same, `amount` may be 0,
  and `spent_at` may not be later than the balance's other transactions
  (422).

### Delete: `DELETE /api/transactions/{uid}` → 204 (optional `If-Match`)

Reverses the balance effect; for a `balance_adjustment` that reverts the
manual change it recorded. A `beginning_balance` cannot be deleted (409
`beginning_balance_undeletable`).

### Confirm: `POST /api/transactions/{uid}/confirm` → 200 + `ETag`

Posts a planned transaction now, as it is. No body needed; `{"spent_at":"…"}`
says when it really happened, not in the future (otherwise the planned time if it has passed, else
now). A posted one is returned unchanged, so retrying is safe. Optional
`If-Match` (409 if it changed while still planned). To change other fields too,
use PUT with `"status":"posted"`.

### Same-currency transfer with `to_amount`

`to_amount` may be omitted or must equal `amount` (422 otherwise). For a
cross-currency transfer with a known received amount (manual rate):

```bash
curl -sS -b "$JAR" -c "$JAR" -X POST "$BASE/api/transactions" -H 'Content-Type: application/json' \
  -d "$(jq -n --arg b "$USD_UID" --arg t "$WALLET_UID" \
        '{type:"transfer", amount:"200", currency:"USD", balance_uid:$b, to_balance_uid:$t,
          to_amount:"6650", spent_at:"2026-10-13T10:00:00+08:00", note:"Wise transfer"}')" \
  | jq '{amount, currency, to_amount, to_currency, exchange_rate, rate_source, rate_date}'
```

## Currencies

```bash
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/currencies" | jq -c '.count, (.currencies[] | select(.code == "THB" or .code == "JPY"))'
```

`{"currencies":[{"code","name","scale","flag"}],"count":n}`, sorted by code. `scale`
is the number of decimals allowed in amounts. `flag` is a display-only emoji
(issuing country's flag from the code's first two letters, e.g. THB → 🇹🇭;
EUR → 🇪🇺, ANG/XCG → 🇨🇼, multi-country XAF/XOF/XCD/XPF → 🌐). Use it when
showing currencies to the user if you like, but always send the plain code
(`"currency": "THB"`), never the flag.

## Exchange rates

`GET /api/exchange-rates?from=USD&to=THB[&date=YYYY-MM-DD]` (login required)
→ `{"from","to","rate","date","source"}`; `rate` = `to` units per 1 `from`.
No `date` = latest. The ECB publishes on working days only, so `date` in the
answer may be earlier than asked. `from == to` → rate `"1"`, source
`same_currency`. Errors: 400 bad query, 422 unsupported pair
(`exchange_rate_unsupported`), 503/502 `exchange_rate_unavailable`. It is a
preview only; writes fetch their own rate.

```bash
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/exchange-rates?from=USD&to=THB&date=2026-10-12" | jq -c .
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/exchange-rates?from=USD&to=VND" | jq -c .
```

Rates are ECB mid-market reference rates for ~30 currencies, not what a bank
charged; use `to_amount` when the user knows the received amount.

## Reports

Read-only summaries, per currency (not converted unless stated). `GET /api/reports` lists
them. Use these instead of paging through every transaction to answer "how
much did I spend / earn" or "what is my net worth".

- `GET /api/reports/income-expense[?from=<date or RFC 3339>&to=<date or RFC 3339>&tz=<zone>]` →
  `{"report","from","to","currencies":[{"currency","income","expense","net",
  "income_count","expense_count","income_by_category":[...],"expense_by_category":[...]}]}`.
  Expenses = `expense`; income = `income` + `return_on_investment`; transfers,
  asset purchases, debt principal and balance adjustments are not counted; a repayment's interest and fees count as expenses.
  Category entries: `{"category_uid","category_name","amount","amount_minor","count"}`
  (largest first; `amount_minor` is a string). 400 on a bad range.
- `GET /api/reports/assets-liabilities` → `{"report","as_of","currencies":[{"currency",
  "assets","liabilities","net","by_type":[...],"accounts":[{"uid","name","type","kind","amount","amount_minor"}]}]}`.
  `amount` is the balance of an asset or the debt of a liability (may be negative).
- `GET /api/reports/investment-summary[?balance_uid=<uid>[,<uid>…]&include_hidden=true&currency=<code>&tz=<zone>]` →
  `{"report","as_of","assets":[...],"hidden_count","currencies":[...],"combined","conversion","income_rates"}`:
  the gain or loss of each `other_asset` over its whole life. Use it for "how is
  this investment doing" or "what have I made or lost". Unlike the reports above
  it also converts.
  - `balance_uid`: only these assets (hidden ones too). Omitted: every visible
    `other_asset`, which may include things like a laptop, so name the assets
    wanted. `include_hidden=true` adds hidden and sold ones; `hidden_count` says
    how many were left out. `currency`: of `combined` and `converted` (default:
    the base currency). `tz`: which day is today for exchange rates (default UTC).
  - Each asset (`balance`, `sold`, `income_by_currency`, `converted`, `error`),
    each entry of `currencies` and `combined` have `invested`, `value`,
    `taken_out`, `income`, `sale_result`, `value_change`, `total_return`,
    `return_percent`. `total_return` = `income` (returns on investment) +
    `sale_result` (gains less losses of sales) + `value_change` (balance
    adjustments, so manual balance edits count, corrections included).
    `return_percent` = `total_return` / `invested`; it ignores how long the
    money was invested.
  - `null` means unknown, not zero. `income`, `total_return` and
    `return_percent`: a rate for a return paid in another currency is missing
    (the asset's `error`); `return_percent` also when `invested` is 0 or less.
    `converted` and `combined`: a rate to their currency is missing
    (`conversion.error`); `combined` also when an asset's income is unknown or
    there are no assets.
  - 400 for a bad parameter or a balance that is not an `other_asset`; 404 for
    one that does not exist.

```bash
curl -sS -b "$JAR" -c "$JAR" -G "$BASE/api/reports/income-expense" \
  -d from=2026-11-01 -d to=2026-11-30 -d tz=Asia/Bangkok | jq -c '.currencies[] | {currency, income, expense, net}'
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/reports/assets-liabilities" | jq -c '.currencies[] | {currency, assets, liabilities, net}'
curl -sS -b "$JAR" -c "$JAR" "$BASE/api/reports/investment-summary" | jq -c '.assets[] | {name: .balance.name, total_return, return_percent}'
```

## Versions (ETag / If-Match)

- Balances and transactions: `version` starts at 1 and goes up on every
  change. A balance's version also goes up whenever a transaction moves it.
- `ETag: "<version>"` on POST, GET and PUT of one record (lists carry
  `version` in each item).
- PUT: `If-Match: "<n>"` (or `W/"<n>"`) or body `"version": n`; both must agree
  if both sent. Missing → 428; malformed → 400; stale → 409 with `current`
  (the record now) and its ETag. The version is checked before validation.
- DELETE: optional `If-Match`; stale → 409.

```bash
curl -sS -b "$JAR" -c "$JAR" -D - -o /dev/null "$BASE/api/balances/$WALLET_UID" | grep -i '^etag'
```

## Error bodies

Real responses (from a test server):

```text
400 {"error":"unknown field \"amount_minor\""}
400 {"error":"uid must be a UUID (xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx)"}
400 {"error":"invalid query parameters","fields":{"type":"must be one of: expense, income, transfer, asset_purchase, return_on_investment, asset_sale, repay_debt, balance_adjustment"}}
401 {"error":"authentication required","code":"unauthenticated"}
403 {"error":"cross-origin request rejected","code":"csrf"}
404 {"error":"transaction not found"}
409 {"error":"version conflict: this transaction was changed since you read it (now at version 2); …","code":"version_conflict","fields":{"version":"is stale; the current version is 2"},"current":{…}}
415 {"error":"Content-Type must be application/json"}
422 {"error":"validation failed","fields":{"balance_uid":"balance \"Wallet\" is in THB but the transaction is in USD; the currencies must match"}}
428 {"error":"this update needs the version it is based on: …","code":"version_required"}
429 {"error":"too many failed attempts; try again later","code":"throttled"}   (header Retry-After: 300)
503 {"error":"the exchange-rate service is unavailable; try again later or provide to_amount (the amount received) manually","code":"exchange_rate_unavailable"}
```

```bash
# 422: category_uid is required (every type but transfer)
curl -sS -b "$JAR" -c "$JAR" -X POST "$BASE/api/transactions" -H 'Content-Type: application/json' \
  -d "$(jq -n --arg b "$WALLET_UID" '{amount:"10", currency:"THB", balance_uid:$b, spent_at:"2026-10-06T12:00:00+08:00"}')"
# 422: currency must match the balance
curl -sS -b "$JAR" -c "$JAR" -X POST "$BASE/api/transactions" -H 'Content-Type: application/json' \
  -d "$(jq -n --arg b "$WALLET_UID" --arg c "$FOOD_UID" '{amount:"10", currency:"USD", balance_uid:$b, category_uid:$c, spent_at:"2026-10-06T12:00:00+08:00"}')"
# 422: no offset in spent_at, too many decimals for JPY... (fields lists each problem)
curl -sS -b "$JAR" -c "$JAR" -X POST "$BASE/api/transactions" -H 'Content-Type: application/json' \
  -d "$(jq -n --arg b "$WALLET_UID" --arg c "$FOOD_UID" '{amount:"10.5", currency:"JPY", balance_uid:$b, category_uid:$c, spent_at:"2026-10-06T12:00:00"}')"
```

## Helper script: `scripts/etr.sh`

Bash + curl + jq. Env: `EXPENSETRACKR_URL`, `EXPENSETRACKR_USERNAME`,
`EXPENSETRACKR_PASSWORD`, `EXPENSETRACKR_COOKIE_JAR` (default
`~/.cache/expensetrackr/cookies.txt`, mode 600). Body on stdout,
`HTTP <status> [ETag "<n>"]` on stderr; exit 0 for 2xx, 1 for other HTTP
statuses, 2 for usage/network/login errors. It logs in when needed (and once
more after a 401), sends JSON with the right content type, never sends
`Origin` / `Sec-Fetch-Site`, and passes the password to curl via a temp file,
not argv.

```bash
ETR=skills/expensetrackr-api/scripts/etr.sh   # path relative to the repo root
$ETR GET /api/balances | jq -r '.balances[].name'
$ETR POST /api/transactions "$(jq -n --arg b "$WALLET_UID" \
  '{amount:"45", currency:"THB", balance_uid:$b, spent_at:"2026-10-09T08:15:00+08:00", note:"Coffee"}')" \
  | jq -r .uid > /tmp/etr-coffee-uid
# edit = GET, keep editable fields, apply a jq filter, PUT with If-Match, retry on 409
$ETR edit "/api/transactions/$(cat /tmp/etr-coffee-uid)" '.note = "Coffee + croissant" | .amount = "95"' | jq '{note, amount, version}'
$ETR DELETE "/api/transactions/$(cat /tmp/etr-coffee-uid)" --if-match 2
$ETR logout
```

`PUT` takes `--if-match N` when you build the body yourself; `edit` works for
`/api/transactions/{uid}`, `/api/balances/{uid}` and `/api/categories/{uid}`.
