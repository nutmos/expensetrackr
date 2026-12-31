# docs

Project documentation that is not code (design notes, decisions, guides).

The code lives at the repo root (`go.mod`, [`cmd/`](../cmd), [`pkg/`](../pkg)).
Start with [Getting started](getting-started.md) to run it and
[Development](development.md) to build and test it (`make help`).

## API documentation

The OpenAPI 3.0 spec is hand-written and embedded in the binary at
[`pkg/apidoc/openapi.yaml`](../pkg/apidoc/openapi.yaml) (the source of truth;
it has to live in a package directory so `go:embed` can include it).

With the server running (`make run`):

- http://127.0.0.1:8080/swagger/ renders it with Swagger UI (vendored,
  fully offline; `/swagger` redirects there).
- http://127.0.0.1:8080/api/openapi.yaml serves the spec as written, and
  http://127.0.0.1:8080/api/openapi.json serves the same document as JSON.

`pkg/api/openapi_test.go` checks that every Gin `/api` route (method + path)
is an operation in the spec and vice versa, and that the response schemas
match the Go JSON shapes.

## Pages

- [Getting started](getting-started.md): requirements, running with Docker
  Compose or from source, flags and the local Postgres.
- [Deploying](deploy.md): the Lightsail deployment (Caddy, HTTPS) and
  serving it behind the Cloudflare proxy.
- [Backups and restore](backups.md): nightly dumps, the encrypted copy off the
  instance and how to restore.
- [Development](development.md): repository and code layout, tests and make
  targets.
- [Data model](data-model.md): transactions and their fields, transaction
  types, balances, categories, users, amounts, dates and the database schema.
- [Planned transactions](planned-transactions.md): design for transactions
  that have not happened yet (issue #386, in progress).
- [API](api.md): every `/api` endpoint and worked `curl` examples.
- [Web page](web.md): how the built-in web page works.
- [AI agents](agents.md): the agent skills in `skills/` and API tokens for
  agents.
- [MCP server](mcp.md): `expense-mcp`, a stdio MCP server that lets LLM
  clients read and update transactions and balances through the API.
- [Open questions](open-questions.md): ideas and decisions still open.
- [User profiles](user-profile.md): the `users` and `user_identities` tables,
  the `/api/users` API, and the auth-readiness decisions.
- [Categories](categories.md): per-user categories stored as one JSON
  row per user (issue #34) and concurrency.
- [Authentication](auth.md): username/password login, sessions,
  first-run setup, public vs protected routes, CSRF and throttling.
- [Exchange rates](exchange-rates.md): cross-currency transfers,
  Frankfurter / ECB rates, caching, failure behaviour.
- [Bulk import](bulk-import.md): `POST /api/transactions/bulk` (up to 500
  items, atomic / partial / dry run), `import_ref` idempotency
  and guidance for agents importing bank statements.
- [Balances](balances.md): automatic adjustment from transactions (sign
  rules), manual overrides via PUT recorded as Balance Adjustment
  transactions, the Beginning Balance recorded with each balance, optimistic locking (`version`, `ETag`, `If-Match`, 428/409).
- [Reports](reports.md): the income & expense and assets & liabilities
  reports (`/api/reports`, the web page's Reports tab) and how to add one.
- [Investment summary](investment-summary.md): design for a report with the
  overall return of each asset (issue #497, not built yet).
- [Currencies](currencies.md): supported ISO 4217 codes, `GET
  /api/currencies`, and how the display-only `flag` emoji is derived.
- [Agent skill](../skills/expensetrackr-api/SKILL.md): `SKILL.md` for LLM
  agents using the HTTP API (auth, CSRF, workflows, errors, safety), with
  [reference.md](../skills/expensetrackr-api/reference.md) and the
  [`etr.sh`](../skills/expensetrackr-api/scripts/etr.sh) curl helper.
