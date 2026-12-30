# Planned transactions (design)

[← Back to the README](../README.md) · [All docs](README.md)

> **Status: design, not implemented yet.** This page is the plan for issue
> [#386](https://github.com/nutmos/expensetrackr/issues/386): transactions that
> are planned but have not happened yet. Each part is a sub-issue of it.

## Summary

- A transaction gets a **`status`**: `posted` (it happened, as today) or
  `planned` (it has not happened yet).
- A planned transaction is a full transaction (any type a user can enter, with
  splits, fees, ...), but it **moves no balance and counts in no total or
  report** until it is posted.
- The server **posts it automatically** when its `spent_at` arrives. The user can
  also post it early, change it or delete it before then.
- Planned amounts are used, clearly marked, in two forecasts: planned spending
  in the budgets report and a projected line in balance movement.

## Today

A transaction may already have a `spent_at` in the future, but it is a normal
entry: its balances move the moment it is saved. Rent dated next Friday lowers
the account today, so the account no longer matches the bank, net worth is off
and the month's spending includes money not spent yet.

## Decisions

| Question | Decision | Why |
|---|---|---|
| How is "future" decided? | By a stored `status`, not by comparing `spent_at` with now | Posting is then one ordinary write: the balance, its version and the transaction change together, and a stale edit gets a 409. Computing it on every read would change balances with no new version |
| Same table or a new one? | Same table (`transactions`) | Types, validation, splits, categories, search, versions, and deleting a balance all work as they are. The cost is that every query that sums or lists must choose a status (see [Reads](#reads)) |
| What happens on the date? | A background job in the server posts it | Nothing to remember. A payment that was late, cancelled or for another amount is corrected afterwards by editing or deleting it, like any other |
| Which types can be planned? | All except `balance_adjustment` and `beginning_balance` | Those two are recorded by the server about the present |
| Must a planned date be in the future? | Not enforced | One whose time has passed is simply posted on the job's next run. A check against the clock would make edits and imports fail depending on when they run |

## Data model

Migration v16 (`pkg/store/migrate_v16.go`):

```sql
ALTER TABLE transactions
    ADD COLUMN status text NOT NULL DEFAULT 'posted'
        CONSTRAINT transactions_status_check CHECK (status IN ('posted', 'planned')),
    ADD CONSTRAINT transactions_planned_check CHECK (
        status = 'posted'
        OR (NOT balance_applied AND type NOT IN ('balance_adjustment', 'beginning_balance')));
CREATE INDEX transactions_planned_idx ON transactions (spent_at_utc, id)
    WHERE status = 'planned';
```

- Every existing row becomes `posted`, **including those dated in the future**:
  their amounts are already in the balances. A user can edit one to planned,
  which takes its effect back out.
- `balance_applied` (JSON `adjusts_balances`) already means "this row's effect is
  in its balances", and the store already skips the effect of a row where it is
  false. A planned row has it false; posting sets it to true.
- The partial index is for the job, which looks for due rows of all users. Lists
  per user keep using `transactions_user_spent_idx`.
- As with any migration, an older build cannot open the database afterwards.

## Writes

The store applies the difference between the old and the new state, so every
change of status falls out of the existing rule "reverse the old effect if it
was applied, apply the new one if it is":

| Write | Balances |
|---|---|
| create, edit or delete a planned transaction | not moved, versions unchanged |
| planned → posted | the full effect is applied |
| posted → planned | the full effect is reversed |
| edit or delete a posted transaction | as today |

While a transaction is planned:

- **It is still fully validated**: balances exist, currencies match, the
  category fits. The currency check is inside `applyEffects` behind
  `AdjustsBalances`, so it has to move out of that condition; otherwise the
  mistake would only surface when the job posts it.
- **Its other side effects wait until it is posted**: `close_account` and
  `entire_asset_sale` don't hide a balance, and it does not pull a beginning
  balance back to an earlier date or limit how late one can be
  (`pullBeginningBalances`, `checkBeginningBalanceDate`).
- **It still counts as a reference**: its category can't be deleted (409), its
  balances can't change currency (409 `balance_in_use`), and deleting a balance
  deletes it too (counted in `deleted_transactions`).
- `import_ref` stays unique per balance across both statuses.

Posted → planned does not show a balance again that posting had hidden, the
same as clearing `close_account` today.

### Exchange rates

A planned cross-currency transfer dated in the future is converted at the latest
rate, which is only an estimate. When it is posted, a **market** rate is looked
up again for the final date; a **manual** `to_amount` is kept. This needs care:
`ConvertTransfer` keeps the stored conversion when amount, balances and local
date are unchanged, which is exactly the case when the job posts a transfer. Going from planned to posted must bypass that shortcut. If no
rate is available it stays planned: a request gets the usual 422 / 502 / 503,
and the job tries again later.

## Posting automatically

A job inside the server process, started from `cmd/server` and stopped before the
store is closed. No extra container or cron entry is needed.

- It runs at startup and then every minute, and posts the planned transactions of
  all users with `spent_at_utc <= now`, oldest first. After downtime it catches up.
- `spent_at` stays as planned, so a payment due while the server was down still
  has its own date and that date's exchange rate.
- **Each transaction is posted on its own**, through the same store update as an
  edit, with the version the job read. Any exchange rate is looked up before the
  database transaction opens.
- **It cannot post twice.** If the user edits, posts or deletes the transaction in
  the meantime, or a second server gets there first, the version no longer
  matches and the job skips it.
- **One failure does not stop the others.** The transaction stays planned, the
  failure is logged without amounts or notes, and it is retried after 1 minute,
  then at growing intervals up to 1 hour. The likely cause is an exchange-rate
  outage. Until it succeeds, the web page shows it as "Due, not posted yet".
- Posting changes the versions of the transaction and its balances. An edit page
  left open shows the existing conflict message.

## Reads

Leaving out the status must be safe, so **posted is the default everywhere** and
planned rows are returned only on request. In the store the zero value of
`ListFilter.Status` means posted.

| Reader | Statuses |
|---|---|
| `GET /api/transactions` | posted; `?status=planned` or `?status=all` for others |
| `GET /api/transactions/:uid` | any |
| `SumFlows` (income & expenses, budgets) | posted; planned separately for the budget forecast |
| Balance transactions, balance movement | posted. **Required for correctness**: they work back from the current amount, so one planned row would shift every opening and closing amount |
| Assets & liabilities, balance totals | unchanged: planned rows never reach a balance |
| `TopExpenseCurrency` (default budget currency) | posted |
| Reference checks (category in use, balance in use, balance delete) | all |

## API

- **`status`** in every transaction response, and accepted by:
  - `POST /api/transactions` and each bulk item: omitted means `posted`, even
    for a future date, so existing clients keep working;
  - `PUT /api/transactions/:uid`: omitted **keeps the stored status**, like
    `import_ref`. A client that doesn't know the field must not post a planned
    transaction by editing its note.
  - 422 on `status` for an unknown value, or `planned` on a server-recorded type.
- **`GET /api/transactions?status=posted|planned|all`**, default `posted`; 400
  otherwise. It combines with the other filters. The order stays newest first.
- **`POST /api/transactions/:uid/post`** posts a planned transaction now, without
  waiting for its date.
  - Optional body `{"spent_at": "…"}`: when it really happened. Without it, the
    planned time is kept if it has passed, else the current time is used, in the
    stored offset.
  - Optional `If-Match` (409 when stale), like `/balances/:uid/hide`. Posting a
    posted transaction changes nothing and returns it, so a double click or a
    race with the job can't move money twice.
  - To change the amount or anything else at the same time, `PUT` with
    `"status": "posted"`.
- **No "due" field.** It would change with the clock while `version` and the
  strong `ETag` stay the same. Clients compare `spent_at` with now.

```bash
curl -s -b jar -X POST http://127.0.0.1:8080/api/transactions \
  -H 'Content-Type: application/json' -H 'Origin: http://127.0.0.1:8080' \
  -d '{"status":"planned","type":"expense","amount":"18000","currency":"THB","balance_uid":"…",
       "category_uid":"…","spent_at":"2027-02-01T09:00:00+07:00","note":"Rent"}'
```

## Web page

- **Form:** a **Planned** switch, available when the date and time are later than
  now. On a new transaction it turns itself on when the date is after today, until
  the user sets it by hand. It never changes by itself when editing. The note
  under the form says that the balance will move on that date.
- **Transactions list:** a **Recorded / Planned** choice at the top, in the URL
  as `/transactions?status=planned`.
  - The planned view lists all dates by default, soonest first. One that is due
    but could not be posted is on top, marked "Due, not posted yet".
  - Its totals are labelled as planned and never mixed with recorded ones.
- **Post now** in a planned row's menu and on its edit page. It asks for the date
  (today, or the planned day if that has passed). If posting fails, it shows why.
- Recorded lists, a balance's page and the statement don't show planned rows.

## Forecasts

- **Budgets:** each budget gets `planned` (and `planned_minor`,
  `planned_count`): planned expenses in that month.
  `spent`, `remaining`, `percent` and `over_budget` keep their meaning. The page
  draws planned as a lighter part after spent, and says when the two together
  go over budget.
- **Balance movement:** `?projected=true` adds a `projection` from today to the
  end of the range: each period's recorded amount plus every planned effect up
  to then. One that is due but not posted yet counts from today.
  It is `null` when the range ends before today. The page draws it as a dashed
  line with the lowest projected amount, to show whether an account runs short.
- Income & expenses and assets & liabilities stay recorded-only.

## AI agents

- MCP: `status` on `create_transaction`, `update_transaction` and
  `list_transactions`, and a new `post_planned_transaction` tool (write).
- Tool descriptions and skills tell the agent to use `planned` for something
  that hasn't happened, and, before recording a payment, to look for a matching
  planned one, or one that was already posted automatically, instead of adding a
  duplicate.

## Work breakdown

In order; a step needs those named after it. The store steps change nothing
visible until step 4.

1. Store: `status` column, migration v16 and model.
2. Store: planned transactions don't move balances (1).
3. Store: lists, reports and sums read posted only (1).
4. API: `status` on create, replace, bulk and list (2, 3).
5. Server: post planned transactions automatically (4).
6. API: post a planned transaction early (5).
7. Web: plan a transaction from the form (5).
8. Web: planned list and "Post now" (6, 7).
9. Budgets: planned spending (4).
10. Balance movement: projected balance (4).
11. MCP server and agent skills (6).

## Not included

- **Recurring transactions** (monthly rent). A rule could later create planned
  transactions, so this design is its first step.
- **Asking before posting.** A per-transaction "wait for me to confirm" option
  could be added later for payments with an uncertain date or amount.
- **Reminders** by email or push.
- **Matching a bank import to planned transactions.** The plan is posted
  on its date, so importing the statement as well records the payment twice,
  unless both use the same `import_ref`.
