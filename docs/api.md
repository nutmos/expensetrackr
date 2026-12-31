# API

[← Back to the README](../README.md) · [All docs](README.md)

Every `/api` endpoint with its responses, then worked `curl` examples. The
authoritative spec is [`openapi.yaml`](../pkg/apidoc/openapi.yaml), served
live at `/swagger/` (see [the docs index](README.md#api-documentation)).

**Authentication** ([docs/auth.md](auth.md)): every `/api` route needs a
session cookie (from `POST /api/auth/login`) or an API token
(`Authorization: Bearer ext_...`) except login, register (first run
only), logout, `/api/healthz`, `/api/readyz` and the OpenAPI documents; otherwise **401**
`{"error":"authentication required","code":"unauthenticated"}`.
State-changing requests must be same-origin (`Origin` / `Sec-Fetch-Site`,
**403** otherwise) and send JSON bodies as `application/json` (**415**).

Resources are identified **only by `uid`** in URLs and JSON: a UUID, v7 for
new records (they sort by creation time) and v4 for records created before
the switch, so treat uids as opaque. The internal integer row id is never
returned or accepted. `Location` headers on create are `/api/transactions/<uid>` and `/api/balances/<uid>`.

All responses are JSON. Every error looks like
`{"error": "message", "fields": {"field": "problem", ...}}`. `fields` appears
only on validation and conflict errors.
- Text (notes, names, descriptions, display name, `import_ref`) must be valid
  UTF-8 without NUL characters (422 on that field; the same in `q` is a 400). Invalid
  UTF-8 inside a JSON body is replaced with U+FFFD while it is decoded.
- Some errors also carry a machine-readable `"code"`: `version_required`,
  `version_conflict` (with `"current"`, the record as it is now),
  `balance_in_use`, `balance_adjustment_readonly` (a write that would
  create a balance adjustment or beginning balance, or change a transaction's
  type to or from one; in practice only seen per item in bulk imports, since
  single writes are rejected with 422 first), or
  `beginning_balance_undeletable` (DELETE of a beginning balance).

**Versioning** applies to balances and transactions (details in
[docs/balances.md](balances.md#3-optimistic-locking-versions)):
- Responses carry `"version"` and `ETag: "<version>"`.
- PUT **must** send `If-Match: "<version>"` (preferred) or
  `"version": <n>` in the body. Neither gives **428**, a stale version gives
  **409** with the current record, and both checks come before 422.
- DELETE accepts an optional `If-Match`.

| Method | Path                 | Success | Notes |
|--------|----------------------|---------|-------|
| POST   | `/api/transactions`      | 201 + transaction, `Location` + `ETag` headers | Moves the balance(s) in the same DB transaction. 422 on validation errors (incl. a missing `category_uid` on any type but transfer, currency ≠ balance currency, `type` `balance_adjustment` or `beginning_balance`), 400 on malformed JSON or unknown fields. Optional `import_ref` (≤ 200 chars, unique per balance; 409 `duplicate_import_ref`). Optional `foreign_amount` + `foreign_currency` (expense, income, asset_purchase, return_on_investment): the amount in another currency, for reference only (never moves a balance; see [docs/data-model.md](data-model.md#foreign-currency-amount)) |
| POST   | `/api/transactions/bulk` | 201 / 200 `{"created","skipped","failed","valid","dry_run","atomic","written","results":[...],"balances":[...]}` | Up to 500 items with the POST body shape (+ `import_ref`); `atomic` (default true: 422 and nothing written if any item fails), `dry_run`. Duplicate `import_ref` per balance → `skipped`. 413 over 500 items, 2 MiB body. See [docs/bulk-import.md](bulk-import.md) |
| GET    | `/api/transactions`      | 200 `{"transactions":[...],"count":n,"next_cursor":...}` | Newest first by spend time. Lists `posted` transactions unless `status=planned` or `status=all` (400 for anything else). Optional `from`, `to` (both inclusive; a date `YYYY-MM-DD` covers that whole day, or an RFC 3339 date-time with offset for an exact time), `tz` (time zone of date-only `from`/`to`: IANA name such as `Asia/Bangkok` or offset such as `+07:00`; default UTC; 400 if invalid), `limit` (1–5000 per page, default 500), `type` (`expense`/`income`/`transfer`/`asset_purchase`/`return_on_investment`/`asset_sale`/`repay_debt`/`balance_adjustment`/`beginning_balance`; 400 if invalid), `category_uid` (UUID; 400 if malformed), `balance_uid` (UUID; source or destination), `q` (search: up to 10 words, 200 characters; every word must appear, case-insensitively, in the note, the source or destination balance name (snapshot or current), the category name, `import_ref`, the type such as `asset sale`, or a currency code; a word that is a number such as `120.50` or `1,250` also matches `amount`, `to_amount` or `foreign_amount` exactly. Use a period for the decimal point. Commas are thousands separators only and must group the whole part in threes, as in `1,250.50`. A word such as `120,50` is searched as text. The API returns 400 if the search is too long). **Paged:** while `next_cursor` is not null, send it back as `cursor` with the same filters for the next page (keyset pagination, stable under inserts and deletes) |
| GET    | `/api/transactions/:uid`  | 200 + transaction | `:uid` is the transaction UUID (case-insensitive). **400** if it is not UUID-shaped (including numeric ids such as `/api/transactions/1`), **404** if no such uid. Same for PUT/DELETE |
| PUT    | `/api/transactions/:uid`  | 200 + updated transaction | Full replace with the same body and rules as POST. An omitted `note` (or `foreign_amount` / `foreign_currency`) clears it; an omitted `import_ref` is kept (`""` clears it), and so are `status` and `auto_post` (see below). Requires `If-Match` or `"version"` (428 / 409). Reverses the old balance effect and applies the new one. On a **balance adjustment** the body may change `amount`, `currency`, `balance_uid` (any balance type), `spent_at`, `note` and `adjustment_direction` (`increase`/`decrease`, required); `type` must be omitted or `balance_adjustment`, and destination, category, `to_amount`, foreign amount and `import_ref` are not allowed (422). A **beginning balance** follows the same rules, except that `type` must be omitted or `beginning_balance`, `balance_uid` cannot change, `amount` may be `0`, and `spent_at` may not be later than the balance's other transactions (422). `adjustment_direction` on any other type is a 422. 404 if missing, 422 for invalid values, 400 for malformed JSON or unknown fields |
| DELETE | `/api/transactions/:uid`  | 204 | Reverses the balance effect (for a balance adjustment: reverts the manual change it recorded). A beginning balance cannot be deleted: 409 `beginning_balance_undeletable`. Optional `If-Match` (409 if stale). 404 if missing |
| POST   | `/api/transactions/:uid/confirm` | 200 + transaction, `ETag` header | Posts a [planned](planned-transactions.md) transaction now and moves its balance(s). Optional body `{"spent_at":"…"}` (when it really happened, not in the future; omitted: the planned time if it has passed, else now in the stored offset). A posted transaction is returned unchanged, so repeating is safe. Optional `If-Match` (409 if a planned one changed). 404 if missing; 422 / 502 / 503 leave it planned |
| POST   | `/api/balances`      | 201 + balance, `Location` header | 422 on validation errors (incl. per-type amount rules), 400 on malformed JSON or unknown fields. Names need not be unique. Records the balance's `beginning_balance` transaction with the starting amount ([balances.md §2a](balances.md#2a-beginning-balance)) |
| GET    | `/api/balances`      | 200 `{"balances":[...],"count":n,"totals":[...]}` | Grouped by type, then by name. Optional `type=` filter (400 if invalid). Optional `payable=1` / `payable=true` returns only `payment_account` and `credit_card` (cannot combine with `type=`). Hidden balances are left out unless `include_hidden=1` / `include_hidden=true`. `totals` covers the returned rows, per currency |
| GET    | `/api/balances/:uid`  | 200 + balance | `:uid` is the balance UUID. 400 if not UUID-shaped (numeric ids are no longer accepted), 404 if missing. Same for PUT/DELETE |
| PUT    | `/api/balances/:uid`  | 200 + updated balance | Full replace (manual override of the amounts; a balance/debt change records a `balance_adjustment` transaction). `type` is required and must equal the stored type (422 on `type` otherwise). `uid` in the body is ignored. Requires `If-Match` or `"version"` (428 / 409). 409 `balance_in_use` for a currency change while transactions reference it. Returns 404, 409, 422 or 400 as for POST |
| DELETE | `/api/balances/:uid`  | 200 `{"deleted_transactions":n}` | Deletes the balance **and every transaction that references it**, reversing their effect on your other balances ([balances.md §5](balances.md#5-hiding-and-deleting-a-balance)). Optional `If-Match` (409 if stale). 404 if missing |
| POST   | `/api/balances/:uid/hide`, `/api/balances/:uid/unhide` | 200 + balance | Hide a balance (kept with its transactions, left out of the list) or show it again. No body; optional `If-Match` (409 if stale) |
| POST   | `/api/categories`      | 201 + category, `Location: /api/categories/<uid>` | Adds to the logged-in user's categories. Optional monthly `budget` / `budget_currency` for expense categories ([Budgets](categories.md#budgets)). 422 on validation errors, 409 duplicate name within the type or 500-category limit reached, 400 malformed JSON / unknown fields |
| GET    | `/api/categories`      | 200 `{"categories":[...],"count":n,"default_budget_currency":"THB"}` | The logged-in user's categories. Expense first, then income, by name. Optional `type=expense\|income` (400 if invalid). `default_budget_currency` is what a budget sent without a currency gets ([Budgets](categories.md#budgets)) |
| GET    | `/api/categories/:uid` | 200 + category | 400 if not UUID-shaped, 404 if missing or another user's |
| PUT    | `/api/categories/:uid` | 200 + updated category | Full replace (omitted description clears it). `type` must be the category's current type: the type is fixed at creation, so a different type is a 422 `category_type_immutable` (create a new category and delete this one instead). 409 duplicate name |
| DELETE | `/api/categories/:uid` | 204 | 409 if any transaction references it; 404 if missing |
| POST   | `/api/auth/register`   | 201 + user | `username`, `password`, optional `display_name`. Anyone on first run (does not log in; use `/api/auth/login`); afterwards only when logged in (403 `registration_closed`) |
| POST   | `/api/auth/login`      | 200 + user, `Set-Cookie: session=…` | Generic 401 `invalid username or password`; 429 after 5 failures (username + IP) for 5 min |
| POST   | `/api/auth/logout`     | 204 | Deletes the session, clears the cookie |
| GET    | `/api/auth/me`         | 200 + user | 401 when signed out (`code: setup_required` before the first account exists) |
| PUT    | `/api/auth/password`   | 204 | `current_password`, `new_password`; logs out all other sessions; 429 after 5 wrong current passwords (per user) for 5 min |
| GET    | `/api/tokens`          | 200 `{"tokens":[...],"count":n}` | Session only. Your active API tokens (display prefix, never the secret) |
| POST   | `/api/tokens`          | 201 + token incl. `token` (shown once) | Session only. `name` (≤ 64 chars), `scopes` (`read`, `write`), optional `expires_in_days` (1–3650); 422 invalid |
| DELETE | `/api/tokens/:uid`     | 204 | Session only. Revokes; 404 not yours / unknown |
| POST   | `/api/users`           | 403 `use_register` | Disabled: create accounts with `POST /api/auth/register` |
| GET    | `/api/users`           | 200 `{"users":[...],"count":1}` | Only your own account |
| GET    | `/api/users/:uid`      | 200 + user | **Your own uid only**: any other uid, existing or not, is 404 (all `/api/users/:uid…` routes). Never includes `password_hash`; `has_password` instead |
| PUT    | `/api/users/:uid`      | 200 + updated user | Full replace of profile fields (omitted username/email removed, preferences → defaults). Read-only fields in the body are ignored. A user with a password keeps their username: 422 `username_required` |
| PATCH  | `/api/users/:uid`      | 200 + updated user | Partial; `preferences` **replaces** the whole object (`null` → defaults); `username`/`email` `null` removes (422 `username_required` for the username of a user with a password) |
| DELETE | `/api/users/:uid`      | 204 | Deletes your account (and its identities, sessions, tokens and data). 409 `last_login_user` for the last user with a password, so first-run registration never reopens. PUT, PATCH and DELETE need a browser session (API token: 403 `session_required`) |
| GET    | `/api/users/:uid/identities` | 200 `{"identities":[...],"count":n}` | Read-only SSO links (empty until SSO exists) |
| GET    | `/api/users/:uid/preferences` | 200 `{"base_currency":"USD"}` | Your own preferences (defaults filled in); another user's uid is 404 |
| PUT    | `/api/users/:uid/preferences` | 200 + preferences | Replaces the whole object (omitted keys → defaults). Own uid only; unsupported `base_currency` or unknown key is a 400 |
| GET    | `/api/reports`         | 200 `{"reports":[{"id","name","description","path"}],"count":n}` | The available report types ([docs/reports.md](reports.md)) |
| GET    | `/api/reports/income-expense` | 200 `{"report","from","to","currencies":[...]}` | Income (incl. returns on investment) and expenses per currency and by category. Optional `from`, `to`, `tz` (as for `/api/transactions`: dates or RFC 3339 date-times, inclusive); 400 if invalid or `to` < `from` |
| GET    | `/api/reports/assets-liabilities` | 200 `{"report","as_of","currencies":[...]}` | Current assets, liabilities and net per currency, by balance type and by account |
| GET    | `/api/reports/budgets` | 200 `{"report","month","from","to","budgets":[...],"rates":[...],"conversion_error"}` | Spending in one month against each expense category's monthly budget (issue #250). Optional `month=YYYY-MM` (default this month) and `tz`. 400 if invalid. See [Reports → Budgets](reports.md#budgets) |
| GET    | `/api/reports/balance-transactions` | 200 `{"report","balance","from","to","opening_amount","closing_amount","money_in","money_out","net","count","transactions":[...]}` | One balance's transactions, oldest first, with money in / out and the amount after each. Required `balance_uid`; optional `from`, `to`, `tz` (as for `/api/transactions`). 400 if a parameter is missing or invalid, 404 unknown balance |
| GET    | `/api/reports/balance-movement` | 200 `{"report","balance","from","to","interval","opening_amount","closing_amount","money_in","money_out","net","count","low","high","points":[...],"converted","conversion"}` | One balance (or debt) at the end of every day, week or month, for a line graph, also converted into the base currency (or `currency`) at the latest rate. Required `balance_uid`; optional `from`, `to`, `tz`, `interval` (`auto`, `day`, `week`, `month`), `currency`, `projected` (`true` adds `"projection"`: the amounts from today on with the planned transactions). 400 if a parameter is missing or invalid or the range has more than 1000 periods, 404 unknown balance |
| GET    | `/api/reports/investment-summary` | 200 `{"report","as_of","assets":[...],"hidden_count","currencies":[...],"combined","conversion","income_rates":[...]}` | The overall return of each `other_asset`: income, sale results and value changes, and that as a percentage of the money put in. Optional `balance_uid` (one or more, separated by commas), `include_hidden` (`true` or `false`), `currency`, `tz`. 400 if invalid or not an `other_asset`, 404 unknown balance. See [Reports → Investments](reports.md#investments) |
| GET    | `/api/currencies`    | 200 `{"currencies":[{"code":"THB","name":"Baht","scale":2,"flag":"🇹🇭"},...],"count":n}` | Supported ISO 4217 codes (from `pkg/money`), sorted by code, with a display-only flag emoji (see below); the web page's currency dropdowns use it |
| GET    | `/api/exchange-rates?from=USD&to=THB&date=YYYY-MM-DD` | 200 `{"from":"USD","to":"THB","rate":"33.615","date":"2026-10-12","source":"frankfurter"}` | Rate preview (cached Frankfurter / ECB rate, or the currency-api for non-ECB currencies with `source` `currency_api`; `date` optional = latest). 400 bad query, 422 unsupported pair, 503/502 rate service down. See [docs/exchange-rates.md](exchange-rates.md) |
| GET    | `/api/healthz`       | 200 `{"status":"ok"}` | The process is up; does not touch the database. The container's health check |
| GET    | `/api/readyz`        | 200 `{"status":"ok","commit":"<hash>"}` | The database answers, and the commit the server was built from. **503** `{"status":"unavailable","commit":"<hash>","error":"database unavailable"}` when it does not ([below](#readiness-and-version)) |
| GET    | `/api/openapi.yaml`  | 200 the OpenAPI 3.0 document | Hand-written spec, embedded in the binary |
| GET    | `/api/openapi.json`  | 200 the same document as JSON | |
| GET    | `/swagger/`, `/swagger` | Swagger UI (HTML) | `/swagger` redirects to `/swagger/`. Assets are vendored and embedded (offline; no CDN). Own, looser CSP (inline styles, `data:` images) |
| GET    | `/reports`, `/reports/:report` | HTML page (reports) | `:report` must be a report id (`income-expense`, `assets-liabilities`, `balance-transactions`, `balance-movement`, `budgets`, `investment-summary`), else 404 |
| GET    | `/`, `/transactions`, `/balances`, `/categories`, `/settings` | HTML page (list) | Same `index.html` for every page path; the client-side router picks the view. Static assets under `/static/` |
| GET    | `/favicon.ico` | 204 | No icon; answered so browsers do not log a 404 |
| GET    | `/<res>/new`, `/<res>/:uid/edit` | HTML page (add / edit form) | `<res>` = `transactions`, `balances` or `categories`. `:uid` must be UUID-shaped (any case), else 404; an unknown uid is reported by the page itself. Other paths → 404 JSON |

## Readiness and version

`GET /api/readyz` is for a deploy or an uptime check asking through the public
address: can the server use its database, and which commit is it running?
It needs no login and ignores credentials. `HEAD` gives the status alone.

- It waits at most 2 seconds for the database, reuses the result for 1 second
  and runs one check at a time, so calling it often costs next to nothing and
  cannot use up the connection pool. It takes one of the pool's 10 connections,
  so it also answers 503 while all of them stay busy for 2 seconds.
- The database's error goes to the server's log, never into the response.
- `Cache-Control: no-store`, so that a CDN does not answer for the server.
- `commit` is the full git hash. The Docker image gets it from the build
  argument `REVISION` (`docker build --build-arg REVISION=$(git rev-parse HEAD)`),
  since `.git` is not in the build context (`make up` passes it); a `go build` in a git checkout
  records it by itself. `-dirty` at the end means uncommitted changes. Otherwise it is `unknown`.

## Examples

Categories:

```bash
CAT_UID=$(curl -s -X POST http://127.0.0.1:8080/api/categories -H 'Content-Type: application/json' \
  -d '{"name":"Food","type":"expense","description":"Groceries and restaurants"}' \
  | python3 -c 'import sys,json; print(json.load(sys.stdin)["uid"])')
# 201 {"uid":"…","name":"Food","type":"expense","description":"Groceries and restaurants","created_at":"…","updated_at":null}

curl -s -X POST http://127.0.0.1:8080/api/transactions -H 'Content-Type: application/json' \
  -d "{\"amount\":\"120.50\",\"currency\":\"THB\",\"balance_uid\":\"$BAL_UID\",\"category_uid\":\"$CAT_UID\",\"spent_at\":\"2026-10-06T21:06:00+08:00\"}"
# 201 {..., "category_uid":"…", ...}   (no category name on the transaction)

curl -s "http://127.0.0.1:8080/api/transactions?category_uid=$CAT_UID"
curl -s -X DELETE "http://127.0.0.1:8080/api/categories/$CAT_UID"
# 409 {"error":"category is used by transactions (1 transaction(s)); it cannot be deleted; move those transactions to another category first"}
```

Create a payable balance first (or use an existing `uid`), then log a transaction
with `balance_uid` and a `category_uid` (`$CAT_UID` from the Categories example
above; required for every type but transfer, repay_debt and asset_sale; on a repay_debt only allowed with `interest_amount` / `fee_amount`, on an asset_sale only with a `gain_loss`). The free-text `account` field is **not** accepted on write
(unknown field → 400); responses still include `account` as the name snapshot.
Responses also have `status` and `auto_post` for
[planned transactions](planned-transactions.md). A transaction with
`"status": "planned"` moves no balance until it is posted.

- **POST and bulk:** omitted `status` means `posted`, also for a future date.
- **PUT:** omitted `status` keeps the stored one. `"posted"` posts a planned
  transaction, `"planned"` takes a posted one out of its balances again.
- **Confirm:** `POST /api/transactions/:uid/confirm` posts a planned one as it
  is, without sending the other fields.
- **`auto_post`:** `true` (the server posts it on its date) when omitted and the
  transaction becomes planned; a PUT of a planned one keeps the stored value.
  Always `false` when posted.
- 422 on `status` for another value, or `planned` on a `balance_adjustment` or
  `beginning_balance`.

```bash
BAL_UID=$(curl -s -X POST http://127.0.0.1:8080/api/balances \
  -H 'Content-Type: application/json' \
  -d '{"name":"Wallet","type":"payment_account","currency":"THB","balance":"10000"}' \
  | python3 -c 'import sys,json; print(json.load(sys.stdin)["uid"])')

curl -s -X POST http://127.0.0.1:8080/api/transactions \
  -H 'Content-Type: application/json' \
  -d "{\"amount\":\"120.50\",\"currency\":\"THB\",\"balance_uid\":\"$BAL_UID\",\"category_uid\":\"$CAT_UID\",\"spent_at\":\"2026-10-06T21:06:00+08:00\",\"note\":\"Lunch\"}"
```

```json
{"uid":"5f0c2e9a-7b1d-4c3e-9a8f-2d6b1e4c7a90","amount":"120.50","amount_minor":12050,"currency":"THB",
 "balance_uid":"a1b2c3d4-e5f6-4789-a012-3456789abcde","account":"Wallet",
 "category_uid":"32b0d51e-e81f-41f0-a77c-38e6ec384153",
 "spent_at":"2026-10-06T21:06:00+08:00","note":"Lunch","created_at":"2026-10-06T13:20:11Z"}
```

Transfer (pay a credit card from a bank account):

```bash
curl -s -X POST http://127.0.0.1:8080/api/transactions -H 'Content-Type: application/json' \
  -d "{\"type\":\"transfer\",\"amount\":\"5000\",\"currency\":\"THB\",\"balance_uid\":\"$BAL_UID\",\"to_balance_uid\":\"$CARD_UID\",\"spent_at\":\"2026-10-07T22:00:00+08:00\"}"
```

```json
{"uid":"…","type":"transfer","amount":"5000.00","amount_minor":500000,"currency":"THB",
 "balance_uid":"…","account":"Wallet","to_balance_uid":"…","to_account":"Credit Card",
 "spent_at":"2026-10-07T22:00:00+08:00","note":"","created_at":"…","updated_at":null}
```

Expense and income rows return `"to_balance_uid":null,"to_account":null`.
`GET /api/transactions?type=income` lists only income;
`?type=balance_adjustment` lists only balance adjustments, and
`?type=beginning_balance` only beginning balances.

Unknown or non-payable `balance_uid` → HTTP 422 on that field:

```json
{"error":"validation failed","fields":{"balance_uid":"does not match any balance"}}
```

Validation error (HTTP 422):

```json
{"error":"validation failed","fields":{
  "currency":"\"XYZ\" is not a supported ISO 4217 currency code (see /api/currencies)",
  "spent_at":"must be an RFC 3339 / ISO 8601 date-time with a timezone offset, e.g. 2026-10-06T21:06:00+08:00"}}
```

Edit: full replace with PUT (there is no PATCH for transactions, balances or
categories; a PATCH there is a 404 like any unknown method). Send the **whole
record**: every editable field, plus the version (`If-Match` or `"version"`).
PUT keeps `uid` and `created_at` and sets `updated_at`:

```bash
curl -s -X PUT http://127.0.0.1:8080/api/transactions/$TX_UID -H 'Content-Type: application/json' \
  -H 'If-Match: "1"' \
  -d "{\"amount\":\"150\",\"currency\":\"THB\",\"balance_uid\":\"$BAL_UID\",\"category_uid\":\"$CAT_UID\",\"spent_at\":\"2026-10-05T09:15:00+07:00\",\"note\":\"pad thai + drink\"}"
# 200 {"uid":"…","amount":"150.00","amount_minor":15000,"currency":"THB",...,"updated_at":"2026-10-06T13:18:11Z"}
```

To change one field, GET the record, change that field and PUT all editable
fields back. **Optional fields are cleared by omitting them (or sending
`""`)**: `note`, `to_balance_uid` on a transaction, `description` on a
category or balance. `category_uid` is required on every transaction type
except transfer, so a PUT must send it. A changed `currency` needs an `amount` that fits the
new currency's decimals (there is no exchange-rate conversion).

Balances:

```bash
curl -s -X POST http://127.0.0.1:8080/api/balances -H 'Content-Type: application/json' \
  -d '{"name":"Credit Card","type":"credit_card","currency":"THB","debt":"52000","limit":"50000"}'
```

```json
{"uid":"a1b2c3d4-e5f6-4789-a012-3456789abcde","name":"Credit Card","type":"credit_card","kind":"liability","currency":"THB","description":"",
 "balance":null,"balance_minor":null,"debt":"52000.00","debt_minor":5200000,"limit":"50000.00","limit_minor":5000000,
 "available":"-2000.00","available_minor":-200000,"over_limit":true,"created_at":"2026-10-07T00:21:55Z","updated_at":null}
```

```bash
curl -s 'http://127.0.0.1:8080/api/balances'
# {"balances":[...],"count":5,"totals":[
#   {"currency":"THB","assets":"95000.50","liabilities":"352000.00","net":"-256999.50",
#    "credit_limit":"550000.00","available_credit":"198000.00"}, ...]}

curl -s -X PUT http://127.0.0.1:8080/api/balances/$BAL_UID -H 'Content-Type: application/json' \
  -H 'If-Match: "1"' -d '{"name":"Cash","type":"payment_account","currency":"THB","balance":"1200.50"}'
# full record; ETag of the last GET. The balance change records a balance_adjustment.

curl -s -X PUT http://127.0.0.1:8080/api/balances/$BAL_UID -H 'Content-Type: application/json' \
  -d '{"version":2,"name":"Cash","type":"credit_card","currency":"THB","debt":"0","limit":"0"}'
# 422 {"error":"validation failed","fields":{"type":"balance type cannot be changed after creation"}}
```

Per-currency totals: `assets` = sum of balances, `liabilities` = sum of debts,
`net` = assets − liabilities, `credit_limit` = sum of limits,
`available_credit` = credit_limit − liabilities. There is no currency conversion.

List with a time window (URL-encode the `+` as `%2B`; an unencoded `+` is also
accepted):

```bash
curl -s 'http://127.0.0.1:8080/api/transactions?from=2026-10-01&to=2026-10-31&tz=Asia/Singapore'
```
