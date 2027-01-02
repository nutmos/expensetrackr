# Web page

[← Back to the README](../README.md) · [All docs](README.md)

How the built-in web page works: pages and navigation, the transaction and
balance forms, and how it talks to the API.

Signed out, the page shows only a **Log in** card (or **Create your account**
on first run); signed in, the header shows the display name and a **Log out**
button. See [docs/auth.md](auth.md).

A small single-page app (TypeScript without a framework, bundled into one `app.js`; see [Web page code](development.md#web-page-code)) with real,
history-friendly URLs. Gin serves the same embedded `index.html` for every page
path, and `lib/router.ts` shows the view for `location.pathname`:

| URL                          | Page |
|------------------------------|------|
| `/`, `/transactions`         | Transactions list (browse only). Date filters live in the query: `/transactions?from=2026-10-01&to=2026-10-31`; they are whole days in the device's current time zone (sent to the API as `tz=<IANA zone>`). Without a range in the URL the list shows the current month, or the date range last applied on any transaction list within the past 24 hours (see below) |
| `/transactions?status=planned` | The same list with [planned transactions](planned-transactions.md) instead of recorded ones, over all dates unless the URL has a range |
| `/transactions/new`          | Add a transaction, step 1: pick the type (Expense, Income, Transfer, Asset Purchase, Return on Investment, Asset Sale, Repay Debt) |
| `/transactions/new?type=<type>` | Add a transaction, step 2: the form with that type selected (it can still be changed there). An unknown `type` shows the picker |
| `/transactions/<uid>/edit`   | Edit a transaction (same form) |
| `/balances`, `/balances/new`, `/balances/<uid>/edit` | Balances list / add / edit. `/balances?hidden=1` also lists hidden balances (the **Show hidden** box) |
| `/balances/<uid>`, `/balances/<uid>?from=…&to=…` | One balance's transactions (opened by clicking its name in the list); the only filter is a date range, defaulting like the transactions list |
| `/categories`, `/categories/new`, `/categories/<uid>/edit` | Categories list / add / edit |
| `/reports`, `/reports/income-expense?from=…&to=…`, `/reports/assets-liabilities`, `/reports/balance-transactions?balance=<uid>[,<uid>…]&from=…&to=…`, `/reports/balance-movement?balance=<uid>[,<uid>…]&from=…&to=…&interval=…`, `/reports/budgets?month=…` | Reports with bar and line charts (see [docs/reports.md](reports.md)); `/reports` opens Income & expenses |
| `/swagger/`                  | API documentation (Swagger UI; opens in a new tab from the header) |

**Default date range (issue #183).** The transactions list and a balance's
transactions page open on the current month (first to last day, device time
zone). When the user applies a date filter on either page (**Filter**, or
**Clear** for all time), the choice is saved in the browser's `localStorage`
(`expensetrackr.dateFilter`) for 24 hours and used by both pages whenever
their URL has no `from`/`to`. A range in the URL always wins; once the 24
hours pass, the default is the current month again. The planned list neither
uses nor changes the saved range.

When no transaction matches the dates or the type, the transactions list says
so ("No transactions during this period.") and, if dates are set, offers
**Show all dates**, which clears the dates and keeps the type.
"No transactions yet." appears only when the account has none (issue #395).

Old hash links (`/#balances`, `/#categories`, `/#transactions`) are rewritten
to the matching path.

**API docs.** The header's **API docs** link opens `/swagger/` (Swagger UI)
in a new tab. The spec is hand-written (`pkg/apidoc/openapi.yaml`) and embedded
in the binary, and the Swagger UI assets are vendored (`swagger-ui-dist`
5.33.1, Apache-2.0), so the docs work without network access. A test
(`pkg/api/openapi_test.go`) fails when a `/api` route is missing from the
spec, or a spec operation has no route.

**Content Security Policy.** Every response carries a strict CSP
(`default-src 'self'`, no inline script or style, no framing) plus
`X-Content-Type-Options`, `X-Frame-Options` and `Referrer-Policy` (see
[auth.md](auth.md#security-headers)). Keep page code in `pkg/web/src/*.ts`
and `style.css`: inline `<script>`, `<style>`, `style=""` and `on…=""` attributes
are blocked. `el.style.x = …` from JS is fine. Swagger UI has its own, looser
CSP (inline styles and `data:` images).

**Currency dropdowns.** The transaction and balance forms pick the currency
from a searchable dropdown (the shared `widgets/combobox.ts`) filled from
`GET /api/currencies`, so the page offers exactly the codes the server accepts
(`pkg/money`). Options read "🇹🇭 THB · Baht"; search matches code or name, and
the submitted value is always the plain code. On the
transaction form, choosing (or changing) the account sets the currency to that
balance's currency; it can still be changed, and the server's mismatch error is
shown. A new balance defaults to your base currency from the **Settings** page
(`USD` until you choose one). When you list **Currencies you use** in Settings
(`preferences.currencies`), the balance, transaction and budget currency
dropdowns offer only those and your base currency (an existing record keeps
its own currency); with the list empty they offer every currency.

**Currency flags.** Each currency in `GET /api/currencies` carries a `flag`
emoji (`pkg/money/flags.go`), shown before the code in the currency dropdowns,
the balance list and totals, the transaction list's Currency column and the
transfer form's "Received amount (🇸🇬 SGD)" label. The flag is the issuing
country's, built from the code's first two letters (ISO 4217 codes start with
the ISO 3166-1 alpha-2 country code: THB → TH → 🇹🇭), with overrides where that
is wrong: EUR → 🇪🇺; ANG and XCG (Netherlands Antillean / Caribbean guilder) →
🇨🇼 Curaçao; XAF, XOF, XCD, XPF (shared by several countries, no common flag)
and other supranational X… codes → 🌐. Flags are display only: requests and
responses elsewhere use plain codes. Systems without flag emoji (e.g. Windows)
show the two letters instead. Details: [docs/currencies.md](currencies.md).

**Phones and narrow screens** (issue #171). Below 640px wide the page
reflows instead of scrolling sideways: the header shows only the display name
(shortened) and **Log out**; the section tabs become a fixed bar at the bottom
with Transactions, Balances, Reports and Settings, while **Categories** and
**API docs** are links at the top of the Settings page (issue #278); the
transactions list's **+ Add transaction** floats above that bar; and the lists
become one card per row: transactions, balances, categories, the balance
totals, the balance transactions report and API tokens. Tables that use the
generic `.stack-table` layout show each cell as a "Label value" line, the
labels copied from the column headers by `labelCells(table)`
(`lib/dom.ts`, called by `fillTable`); call it after rendering the rows of any new such table. Form
fields use 16px text there so iOS Safari does not zoom in on focus. The rules
apply to the screen only, so printing (Export PDF) keeps the full table.

**Uids are never shown on the page.** They identify records only behind the
scenes: in row `data-uid` attributes, dropdown option values, edit URLs
(`/<res>/<uid>/edit`) and API calls. Headings, rows, tooltips, messages and
confirmations use human labels instead. For example, an edit page is titled
"Edit transaction: 120.50 THB, 2026-10-08 12:30:00" or "Edit balance “Wallet”".

**Share** (issue #247). Transaction rows (on the transactions list and on a
balance's page) have **Share** in their actions menu, balance rows have a
**Share** icon button (a tray with an arrow), and a balance's page has a **Share** button next to **Edit balance**,
for pointing an AI agent (or a person) at that record. It shares a short text:
a human summary, the record's uid, how to fetch it (`GET /api/transactions/<uid>`
or MCP `get_transaction`; `GET /api/balances/<uid>` or MCP `get_balance`) and a
link to its page (a balance's page link keeps the current date range):

```text
Expense transaction: 120.50 THB · 08 Oct 2026 12:30 · Wallet · Food · “lunch”
Transaction uid: 0f8c…
API: GET /api/transactions/0f8c… · MCP: get_transaction
Link: https://expenses.example.com/transactions/0f8c…/edit
```

On phones and tablets (coarse pointer) it opens the system share sheet; elsewhere
it copies the text to the clipboard and the button briefly shows a check mark
("Copied ✓" on the balance page and in a row's actions menu, which then closes).
Without clipboard access (e.g. plain http on another host) the text is shown in
a prompt to copy by hand. This shared text is the only place a uid is given
to the user; it is still never rendered on the page.

**Navigation**

- List pages are browse-only: list, filters, totals, and per-row actions
  (balances: **Edit** only; Delete is on the balance's edit page, issue #226).
  There is no inline form.
- **Transaction row actions** (issue #276): on the transactions list and on a
  balance's page each row has one "⋯" button that opens a small menu with
  **Edit** and **Share** (a planned one also has **Confirm…**, first), so the actions take a single narrow column and
  Account and Note keep the room. It opens on click or tap; from the keyboard
  Enter, Space or ↓ open it on the first item, ↑/↓ move, Escape closes it and
  returns focus to the button. Clicking elsewhere closes it, and it follows
  its row while the page scrolls. **Delete** is on the transaction's edit
  page only, which keeps it a deliberate step.
- The **+ Add …** button at the top right of each list opens its add page.
  **Edit** on a row opens the edit page. Both are real links, so they can also
  open in a new tab.
- On a form page, **Save** (on success), **Cancel**, **← List** and **Esc**
  return to the list you came from, with its filters. The list then shows a
  confirmation message and highlights the saved row. This steps back in
  history, so the add/edit page does not stay in the back stack. A form page
  opened directly (bookmark/reload) replaces itself with the plain list
  instead.
- In-app links use `history.pushState`, so the browser back and forward
  buttons move between lists and form pages as expected. Every page can be
  reloaded or bookmarked.
- Validation errors (422/409) stay on the form page, shown next to each field.
- An edit page for a uid that no longer exists shows "does not exist" and
  hides the form.

**Transactions**

- The list is newest first, with a **Search** box, a date filter (whole days in
  the device's time zone), a Type filter and per-currency totals. Search finds
  transactions where every word appears in the note, a balance name, the
  category name, the import reference, the type or a currency, or where a
  number equals the amount (see `q` in [API](api.md)); it combines with the
  other filters and is kept in the URL (`/transactions?q=lunch`). Expenses and income are summed
  separately (returns on investment count as income, the interest and fees of a debt
  repayment as spent); transfers, asset purchases, debt principal and balance
  adjustments are excluded from both. A repayment's interest and fees are shown
  under its amount.
- Amounts follow one rule (issue #280): money out has a minus sign in the text
  colour, money in a plus sign in green, and transfers, asset purchases, asset
  sales and debt repayments have no sign. Zero has no sign either. The
  totals use the same signs. A balance's transactions page shows the effect on
  that balance instead: everything under In has a plus and everything under Out
  a minus, transfers and debt repayments included; only beginning balances and
  balance adjustments have no sign there.
- **Balance Adjustment** rows (recorded by manual balance edits) are
  muted (issue #281), with their own label, a signed amount (+/−), and the same actions menu and
  edit-page Delete as other rows. Their edit form keeps the type (shown but disabled), lets you pick
  any balance, and adds a **Direction** select (Increase / Decrease) with a
  hint saying whether it raises or lowers the balance or the debt. Saving
  moves the balance(s) by the difference; deleting (after a confirmation
  that says so) reverts the change.
- **Beginning Balance** rows (one per balance, recorded when it is created)
  look like balance adjustments, but their amount has a sign only when the
  balance started below zero, and their edit page
  has no Delete. Their edit form keeps the type and the balance (both shown,
  disabled), has the **Direction** select (Increase = started at the amount,
  Decrease = started below zero), and accepts an amount of 0. A transaction
  dated before it moves it back to that date. The new-balance form says that
  the starting amount is recorded this way.
- Columns: time (shown in the device's time zone, with the stored value on
  hover, and an "edited" marker), Type, Amount,
  Currency, Account ("from → to" for transfers, asset purchases and debt repayments, "investment → account" for returns on investment, "asset → account" for asset sales), Category, Note.
- The category name is looked up client-side from `/api/categories` by
  `category_uid` (for a split transaction, each split's `category_uid`).
- The form has a **Type** selector (Expense / Income / Transfer / Asset Purchase / Return on Investment / Asset Sale / Repay Debt; balance
  adjustments cannot be entered, only edited). The source
  dropdown lists only the balance types allowed for that type, grouped under
  headings (Payment accounts, Credit cards, Other assets, Other liabilities).
  Each option shows the balance's name and current amount, e.g. "Wallet ·
  SGD 50.00" (typing a heading such as "card" still filters to that group). Its label
  changes to "Payment account", "Received into", "From (source)" or "Paid from". A **To
  (destination)** dropdown appears only for transfers (any balance) and asset
  purchases (other assets only); for a return on investment it is labelled
  **Investment** (other assets only), for an asset sale **Asset sold** (other
  assets only; the money is received into a payment account or credit card),
  and for a debt repayment **Debt repaid** (credit cards and other
  liabilities only; paid from a payment account).
- For a debt repayment the amount is labelled **Principal**, and an optional
  **Interest and fees** pair of inputs is shown, with the total paid from the
  account underneath. Only the principal lowers the debt. A **Close the
  account** box ("Last repayment: close this account") comes after **Debt
  repaid**: ticking it (or picking another card or loan while it is ticked)
  fills in the **Principal** with the remaining debt, which can still be
  changed; saving hides the card or loan (see [Balances](balances.md)). The
  list shows "account closed" under the amount.
- For an asset sale the money is received into a payment account or credit
  card only (other assets and liabilities are not offered). **Asset sold**
  and an **Entire asset sale** switch come right after it, before the amount:
  switching it on (or picking another asset while it is on) fills in the
  **Principal** with the asset's current balance, which can still be changed;
  saving hides the asset (see [Balances](balances.md)). The principal is what
  the asset goes down by. A **Total received** input and an optional
  **Gain / loss** input follow the currency (positive for a gain, negative
  such as `-20` for a loss). They fill each other in (total received =
  principal + gain / loss): type the money received to get the gain or loss,
  or type the gain or loss to see the total. Changing the principal keeps the
  one typed last and recomputes the other. Only the gain / loss is saved. The
  list shows the gain or loss, and "entire asset", under the amount.
- **Category** is required (except for transfers, where it is hidden, and
  debt repayments, where it appears as an optional "Category of interest &
  fees" only once interest or fees are filled in, and asset sales, where it
  appears as an optional "Category of the gain" (income categories) or
  "Category of the loss" (expense categories) once a gain or loss is filled
  in) and
  lists only categories of the selected type (expense categories for asset
  purchases, income categories for returns on investment). With no category
  of that type yet, a hint says to add one first. Editing an older
  transaction saved without a category asks for one before it can be saved.
- **Split into several categories** (expenses and income, issue #237): the
  link under the category turns the category into a list of splits, each
  with an amount (calculations allowed), a category and an optional note.
  It starts with the current amount and category plus an empty row; **Add
  split** adds rows (up to 50), × removes one (at least 2 stay). The amount
  becomes read-only and shows the total of the splits; the server works out
  the saved amount from them. **Don’t split** goes back to one category (the
  first split's) and keeps the total. Changing the type to one that cannot be
  split does the same. In the list, the category column shows the splits'
  categories, e.g. "Groceries + Household".
- **Foreign currency amount (optional)**, shown for expenses, income, asset
  purchases and returns on investment: an amount plus a currency picker for
  what it cost or paid in another currency (e.g. a USD purchase charged to a
  THB card). It is for reference only; the list shows it in small text under
  the amount, and it is not part of the totals or balances.
- Time is entered in the device's local time zone. A preview shows the exact
  RFC 3339 value that will be saved, with the device's offset for that date.
  The fields read "06 Oct 2026" and "21:06" (or "9:06 PM"). On a desktop
  (mouse or trackpad) they are typed, with no pop-up picker, and show the
  browser's own format while being edited; on touch devices a tap opens the
  picker.
- **Planned** (issue #403, see [Planned transactions](planned-transactions.md)):
  a switch under the date, offered when the date and time are later than now, and
  always for a transaction that is already planned. It is never offered for a
  balance adjustment or beginning balance.
  - On a new transaction it turns on when the date is after today (device time
    zone) and off when it is not, until the user sets it by hand. On an edit
    it never changes by itself. If the date moves out of the future on
    one that was not planned already, the switch goes away and the note under the form
    says that it is not planned.
  - While it is on, **On the date** offers **Post automatically** (the default) or
    **I’ll confirm it**.
  - The note under the form says when the balances move: on the date, once
    confirmed, or on saving when Planned is off. For a transfer between
    currencies the received amount is marked as an estimate.
  - The form always sends `status` and `auto_post`, so what it shows is what is
    saved. After saving a planned one you return to the list you came from,
    whose message says "Saved as planned" and links to the planned list
    (**Show planned**).
- **Planned list** (issue #405): **Recorded / Planned** at the top of the list
  are links, so back and forward move between them. The search and the type go
  along; the dates belong to each view. The Planned link says how many are past
  their date ("2 past their date"), whatever the filters; if that count can't
  be loaded it is left out.
  - All pages are loaded, then sorted soonest first, so those past their date
    are on top. "Past" is compared with the device's current time: one due later
    today is not past.
  - The **Posting** column says "Automatic" or "Manual", and for a past one
    "Due, not posted yet" or "Overdue, confirm it".
  - The totals are "Planned spending" and "Planned income" per currency; a
    day's total says "Planned". Recorded and planned amounts are never added up.
- **Confirm** (row menu and edit page of a planned transaction) asks for the
  date it happened: the planned day, or today if that is still to come. A later
  day than today is refused. The planned day keeps its time, today gets the
  current time and any other day the planned time of day.
  - If the server refuses (e.g. no exchange rate), the dialog shows why and
    stays open; the transaction is still planned.
  - If it was changed or deleted meanwhile, nothing is posted: the list says so
    and reloads, the edit page shows its conflict message.
  - On the edit page, unsaved changes have to be saved first.
  - Afterwards the message says when it was recorded, and in the list it has the
    keyboard focus.
- The add page remembers the last expense currency and account. Picking a
  balance fills in its currency (they must match).
- Saving moves the balance(s), unless the transaction is planned; a note under the form explains the rules. Edits
  send the loaded version, and a conflict (the transaction changed in another
  tab) shows a message with a **Reload latest transaction** button.

**Balances**

- The list is grouped by type, with counts. Assets show their balance.
  Liabilities show debt, limit and available. A red "over limit" badge marks
  debt above the limit. Asset amounts are shown in black and liability debts
  in amber, with the amount owed as a positive number; any negative amount
  (an overdrawn account, a card in credit) is shown in brackets, e.g.
  `(1,234.50)` (issue #188). There is also a per-currency totals table.
- Clicking a balance's name opens its transactions page (`/balances/<uid>`,
  issue #175): every transaction that moved the balance (as source or
  destination), newest first, with **In** / **Out** in the balance's currency
  and the balance (or debt) after each one, above a summary of the opening
  and closing amounts and the money in / out. The only filter is a **From** /
  **To** date range (whole days in the device's time zone, kept in the URL);
  with none, all transactions are shown. Each row has **Edit**, and saving or
  cancelling the transaction (or **Edit balance**) returns to this page. It
  uses `GET /api/reports/balance-transactions` (see [docs/reports.md](reports.md)).
- The form's amount fields follow the type: **Balance** for assets,
  **Debt** + **Limit** for liabilities. Hidden fields are not sent.
- On the edit page the **Type** selector is disabled, because types can't
  change after creation. A hint notes that typed amounts override the
  automatic ones and that a balance/debt change is recorded as a Balance
  Adjustment transaction. If the balance changed since the page was
  loaded (e.g. a transaction was saved), saving shows a conflict message with
  a **Reload latest values** button instead of overwriting.

**Categories**

- The list is grouped into expense and income categories.
- On the edit page the **Type** is locked (shown but disabled): a
  category's type is fixed when it is created. To use the other type, add a
  new category and delete the old one.
- **Delete** of a category still used by transactions shows the 409 message
  on the list.

**Reports**

- Sub-tabs pick the report. Charts are plain DOM bars (widths set from JS,
  which the CSP allows); each currency is its own section, never converted.
- **Income & expenses**: From / To dates or This month / Last month / This
  year / All time; Income vs Expenses bars, the net, then expenses and income
  by category with each one's share. The range is kept in the URL.
- **Assets & liabilities**: Assets vs Liabilities bars with the net worth,
  then one bar per account. Negative amounts are hatched and labelled
  "overdrawn" / "in credit".
- **Balance transactions** and **Balance movement** let you pick one or
  more visible balances and a date range. The URL keeps your selection.
  To include a hidden balance, open **Balances**, tick **Show hidden**,
  then choose **Show** beside the balance and return to the report.
  - **Balance transactions** lists money in, money out and the running
    balance (debt for a liability). Each table is closed until you press
    **Show transactions**. **Export PDF** opens the browser's print dialog.
    Choose **Save as PDF** to save the statement.
  - **Balance movement** plots the balance or debt at the end of each
    day, week or month.

User data is only inserted with `textContent` / input `.value` (never
`innerHTML`), so HTML in notes or names is shown as text.
