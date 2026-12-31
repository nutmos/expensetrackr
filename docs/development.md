# Development

[← Back to the README](../README.md) · [All docs](README.md)

Repository layout, tests and make targets, and a map of the code.

## Repository layout

Modelled on [prometheus-operator](https://github.com/prometheus-operator/prometheus-operator):
`go.mod` at the repo root, binaries under `cmd/`, packages under `pkg/`, a
`Makefile` for common tasks, and documentation in its own folder. Everything
runs from the repo root; no `cd` needed.

```
go.mod, go.sum   module github.com/nutmos/expensetrackr
Makefile         build / run / test / vet / fmt / clean, up / down (Docker)
Dockerfile       server image (multi-stage: Go build -> small Alpine, non-root)
compose.yaml     local stack: Postgres ("db") + the server ("app")
dev/             files for the local stack (Postgres init script) and the version check
e2e/             end-to-end tests: Playwright (Node) drives the web page against the real server
cmd/server/      the expense-server binary (main package)
cmd/mcp/         the expense-mcp binary: MCP server (stdio) for LLM clients
pkg/             library packages (api, store, transaction, balance, category, user,
                 money, validate, helper), pkg/web (embedded web page) and pkg/apidoc
                 (embedded OpenAPI spec + offline Swagger UI)
docs/            project documentation (non-code)
skills/          AI-agent skills (SKILL.md): run the server, use the API, log a transaction, raise a PR; golang-* Go skills from samber/cc-skills-golang; typescript-expert from sickn33/agentic-awesome-skills; code-review-skill from awesome-skills/code-review-skill
README.md
bin/, server.log local runtime files (git-ignored)
```

Import packages as `github.com/nutmos/expensetrackr/pkg/<name>`. The web page
lives in `pkg/web` (an embed package like any other), not a root `web/` folder,
so all Go code other than `cmd/` lives under `pkg/`.

## Test

```bash
make check        # fmt-check + vet + lint + web-check + test
# or individually
make fmt          # gofmt -s -w cmd pkg
make vet          # go vet ./...
make test         # go test ./...
```

| Target      | Does                                                        |
|-------------|-------------------------------------------------------------|
| `web`       | bundle the web page's TypeScript (`pkg/web/src`) into the scripts the server embeds |
| `web-check` | type-check that TypeScript with `tsc` (needs Node 22+)      |
| `build`     | `web`, then `go build -o bin/expense-server ./cmd/server`   |
| `build-mcp` | `go build -o bin/expense-mcp ./cmd/mcp` (MCP server, [docs/mcp.md](mcp.md)) |
| `run`       | `build`, then `./bin/expense-server -addr $(ADDR)` against `EXPENSE_DATABASE_URL` (default: the local Postgres) |
| `test`      | `web`, then `go test ./...`                                 |
| `test-race` | `web`, then `go test -race ./...` with `CGO_ENABLED=1` (needs a C compiler) |
| `e2e`       | `build`, then the end-to-end tests in `e2e/` (needs Node and Postgres; see below). `E2E_ARGS` passes Playwright options |
| `vulncheck` | `govulncheck ./...`: known vulnerabilities your code can reach |
| `versions-check` | fails if the Postgres versions (`compose.yaml`, workflows, `deploy.sh`), the Caddy versions (deploy test Dockerfile and `deploy.sh`) or the Go versions (`go.mod`, `Dockerfile`) differ |
| `vet`       | `go vet ./...`                                              |
| `fmt`       | `gofmt -s -w cmd pkg`                                       |
| `fmt-check` | fails if any file needs gofmt                               |
| `caddy-check` | `caddy validate` on the production Caddyfile in every TLS mode (needs Docker and openssl) |
| `image-test` | build the image (or take `TEST_IMAGE`), start it on Postgres, then upgrade from the published `latest` (see below) |
| `deploy-test` | run `deploy.sh` against stub images (see below); `DEPLOY_SCENARIOS` picks scenarios |
| `retention-test` | check which database dumps `deploy.sh` and `backup.sh` keep (no Docker); `deploy-test` runs it first |
| `check`     | `fmt-check` + `vet` + `lint` + `web-check` + `test`         |
| `up`        | build the image and start server + Postgres in Docker (`compose.yaml`); wait until healthy |
| `down`      | stop the Docker server and Postgres; data is kept           |
| `logs`      | follow the Docker server's logs                             |
| `db-up`     | start the local Postgres (`compose.yaml`) and wait until it is ready |
| `db-down`   | stop it; the data is kept                                   |
| `db-reset`  | stop it and **delete** its data volume                      |
| `db-psql`   | `psql` on the local development database                    |
| `clean`     | `rm -rf bin` (never touches the database)                   |
| `help`      | lists targets (default)                                     |

The Makefile exports `GOTOOLCHAIN=local` and `CGO_ENABLED=0` unless already set.

Store and handler tests need Postgres: `make db-up`, then `make test`. Each
test gets its **own empty schema** in the `expense_test` database
(`pkg/store/storetest`), dropped when the test ends, so tests run in parallel
and never touch the development data. Without `EXPENSE_TEST_DATABASE_URL`
(e.g. plain `go test` without the Makefile) those tests are **skipped** with a
message; in CI (`CI=true`) a missing URL is a failure instead.

## Web page code

The page's code is TypeScript in `pkg/web/src/`: ES modules without a
framework:

- `lib/` has what the pages share: requests, the router, dates, exact decimal
  amounts, tables, form errors.
- `widgets/` has the form fields and menus built on native elements: searchable
  dropdowns, calculator fields, the row menu.
- `pages/` has a module or folder per page. A page imports from `lib/` and
  `widgets/`, never the other way round.

The only runtime dependency is [fraction.js](https://github.com/rawify/Fraction.js),
which does the exact arithmetic behind `lib/decimal.ts`. A copy is in
`pkg/web/vendor/` (see `VENDOR.md` there), so that building needs no `npm`.

Two tools work on the code:

- **`make web`** bundles `src/main.ts` and everything it imports into
  `pkg/web/static/app.js` with [esbuild](https://esbuild.github.io), which is
  pinned as a Go tool in `go.mod`, so building needs **no Node**. `make build`,
  `run`, `test` and `e2e` run it first. esbuild strips the types without
  checking them.
- **`make web-check`** type-checks with `tsc` (`strict`), using the TypeScript
  version in `pkg/web/package.json`. This one needs Node; CI runs it too.

The built `.js` files are not committed. Run `make web` before a plain
`go build`, `go run` or `go test`, and after changing a `.ts` file: a server
built without `app.js` stops at startup and says so.

`src/api.ts` holds the types of the API's responses. It is written by hand to
match `pkg/apidoc/openapi.yaml`, so change both together. `src/lib/dom.ts` has the
typed element lookups (`$input("#amount").value`).
`src/swagger-initializer.ts` is the odd one out: it is built on its own, into
`pkg/apidoc/swagger-ui/`.

## End-to-end tests

`e2e/` holds browser tests (issue #230) written with
[Playwright](https://playwright.dev): they start the **real server binary**
against a **fresh Postgres schema** and use the web page the way a person
would, in Chromium. They catch what the Go handler tests cannot: the
code of the page, the routing, the CSP, and the page and the API
working together.

```bash
make db-up                                  # Postgres (once)
(cd e2e && npm ci && npx playwright install chromium)   # once; needs Node 22+
make e2e                                    # build, then run every test
make e2e E2E_ARGS="tests/balances.spec.ts --headed"     # one file, with a visible browser
make e2e E2E_ARGS="--ui"                    # Playwright's UI mode
```

How a run works:

1. **`global-setup.ts`** creates a schema named `e2e_<random>` in the test
   database (`EXPENSE_TEST_DATABASE_URL`, which the Makefile sets, or
   `E2E_DATABASE_URL`), starts the server on it at `127.0.0.1:18080`
   (`E2E_PORT` to change), waits for `/api/healthz`, and when the run ends
   stops the server and drops the schema (`E2E_KEEP_SCHEMA=1` keeps it for
   a look). Exchange-rate lookups go to a closed local port, so no test
   needs the internet. `make e2e` runs the binary it just built
   (`E2E_SERVER_BIN`); `npx playwright test` on its own builds
   `bin/expense-server-e2e` first.
2. **`tests/first-run.setup.ts`** (project `first-run`) creates the first
   account through the **Create account** page, as on a new install, and
   saves its session.
3. Every other test gets **its own new account**, registered with that
   session (fixture `account` in `tests/fixtures.ts`), with `page` already
   logged in. Tests never see each other's data, so they run in parallel.
   Preconditions (balances, categories, transactions) are created through
   the API (fixture `api`); the thing under test goes through the page.
4. A test **fails if the page throws** or reports a **Content Security
   Policy** violation.

| Spec | Covers |
|---|---|
| `first-run.setup.ts` | First-run Create account, login, registration closed afterwards |
| `auth.spec.ts` | Log in, reload, log out, wrong password, one account cannot see another's data |
| `balances.spec.ts` | Add (asset and credit card), totals, validation, edit (balance adjustment), balance page, hide/show, delete with transactions |
| `categories.spec.ts` | Add, rename, delete, duplicate name |
| `transactions.spec.ts` | Expense, income and transfer through the form and their effect on balances, edit, delete, validation, search and type filters in the URL, empty periods, back/forward |
| `planned.spec.ts`, `planned-list.spec.ts` | Planning a transaction from the form; the Planned list, its marks and totals, and Confirm |
| `reports.spec.ts` | Income & expenses, assets & liabilities, balance transactions |
| `settings.spec.ts` | Base currency, currencies you use (limits the currency pickers), password change, API token create/use/revoke |
| `mobile.spec.ts` | `@mobile`: phone layout (no sideways scrolling, the bottom bar and Add button) and adding an expense; also run on a Pixel 7 (project `mobile`) |

On a failure Playwright keeps a trace, a screenshot and the page's state
under `e2e/test-results/` (open a trace with
`npx playwright show-trace <file>`); the server's log is
`e2e/test-results/server.log`. In CI these, and the HTML report, are
uploaded as the `e2e-report` artifact. `npm run typecheck` (in `e2e/`)
type-checks the tests.

Writing tests: prefer roles and labels (`getByRole`, `getByLabel`) and the
page's ids over CSS details; use `choose()` from `fixtures.ts` for the
searchable dropdowns; and assert on what a person sees (text in a row, a
confirmation) plus, where it matters, the resulting API state.

## Image and deploy tests

Both live in `deploy/lightsail/test/`, need Docker, and run in CI (issue #437):
`image-test` in the **Docker image** job, on the image a release publishes, and
`deploy-test` in a job of its own. Neither is part of `make check`.

**`make image-test`** (also needs curl and jq) starts the image on a Postgres
of the production version and waits for its health check, fetches the page,
and registers and logs in the first account. Then it starts the **published**
`ghcr.io/nutmos/expensetrackr:latest` on an empty database, creates balances
and transactions through its API, starts the new image on the same database
and compares them. If the published image cannot be pulled the test **fails**:
nothing is skipped. `UPGRADE_FROM=<local image>` upgrades from another image.

**`make deploy-test`** runs the real `deploy.sh` in a temporary directory,
with stub app images from a local registry and stand-ins for `sudo` and
`systemctl`, and checks what each run leaves behind: which app runs, whether
the data is there, the exit status and whether the site answers. It uses the
production container names and ports 80 and 443, so it **refuses to run** if
any container or volume named `expensetrackr-*` exists (that includes the
`make up` / `make db-up` containers).

```bash
deploy/lightsail/test/deploy-test.sh --list      # the scenarios
make deploy-test DEPLOY_SCENARIOS="terminated latest"
```

It shortens the script's health-check waits in its copy, and fails at once if
`deploy.sh` no longer contains the lines it rewrites.

**`make retention-test`** (no Docker; `deploy-test` runs it first) runs the
pruning code of `deploy.sh` and `backup.sh` on empty files with chosen names
and checks which are kept.

## Package boundaries

Some packages are meant to be reusable outside the server: `money`,
`timerange`, `validate`, `auth`, `fx`, `mcp`, `helper`, `clock` and
`common_type`. A `depguard` rule in [`.golangci.yml`](../.golangci.yml)
(`make lint`) stops their non-test files from importing `pkg/api`,
`pkg/store`, `pkg/web`, `pkg/apidoc`, `cmd/...`, gin or pgx. Tests may (the
`pkg/mcp` tests start a real API server). To make another package reusable,
add it to the rule's `files`.

## Merging requires a passing CI

The **CI** workflow ([`.github/workflows/ci.yml`](../.github/workflows/ci.yml))
runs on every pull request, and as the first step of a release. It ends with a
**CI passed** job that depends on every other job (build, Docker image with its
upgrade test, format check, vet, web type check, tests, race tests, end-to-end
tests, lint, govulncheck, deploy script tests). The jobs run side by side. **CI
passed** runs even when one of them fails and fails itself unless all of them
succeeded (a failed, cancelled or skipped job counts as a failure).

Because `govulncheck` is one of them, a newly published vulnerability blocks
merges and releases, also unrelated ones, until it is fixed. A second workflow,
[`govulncheck.yml`](../.github/workflows/govulncheck.yml), scans `main` every
week and opens an issue (or comments on the open one) when it fails.

Two rulesets protect the default branch:

| File | Ruleset | What it does |
|---|---|---|
| [`.github/rulesets/main.json`](../.github/rulesets/main.json) | `main: require CI` | makes **CI passed** a required status check, so GitHub refuses to merge a pull request until it is green |
| [`.github/rulesets/main-nopush.json`](../.github/rulesets/main-nopush.json) | `main-nopush` | requires a pull request, blocks force pushes and branch deletion, and sets the approval count to zero with extra approval enabled for unattributed changes |

Rulesets are repository settings, not files GitHub reads from the repo: the
files are copies, so change both together. To apply one to a repository:

1. **Settings → Rules → Rulesets → New ruleset → Import a ruleset**.
2. Pick the file and click **Create**.

Only this one check is required, so adding, removing or renaming a CI job
needs no settings change: just keep it in the `needs:` list of `ci-passed`.

Nobody can push straight to `main`: every change goes through a pull request.
Neither ruleset has anyone on its bypass list. Adding yourself to the list of
`main: require CI` alone would not allow a direct push, because `main-nopush`
still requires a pull request.

## Container image (CI)

The **Docker image** job of CI builds the [`Dockerfile`](../Dockerfile) and
runs the result. A release
([`release.yml`](../.github/workflows/release.yml),
[docs/deploy.md](deploy.md#releases)) then pushes that same build to
`ghcr.io/nutmos/expensetrackr`, without building again:

| Trigger | What happens |
|---|---|
| Push to `main` | After CI passes, publishes `sha-<commit>` for `linux/amd64` and `linux/arm64`. The newest release updates `latest` and [checks whether to deploy](deploy.md#releases) |
| CI fails on `main` | Nothing is published |
| A pull request changes `Dockerfile`, `.dockerignore`, `go.mod`/`go.sum`, `ci.yml` or `release.yml` | CI builds both platforms, **pushes nothing** |
| Any other pull request | CI builds `linux/amd64`, **pushes nothing** |
| **Run workflow** on `Release` | Runs CI on the selected ref. Only `main` can publish and deploy after CI passes |

To deploy an existing image without running CI again, run **Deploy (Lightsail)**
on `main` with its published `sha-<commit>` tag. This also works during a
[deployment hold](deploy.md#rolling-back-and-holding-deploys).

An existing `sha-` tag is never overwritten, and `latest` does not move back to
an older commit. It logs in with the built-in `GITHUB_TOKEN`
(`packages: write`); no secrets are needed. The Go stage cross-compiles
natively for each target (`--platform=$BUILDPLATFORM`, `GOOS`/`GOARCH`); QEMU
only runs the small Alpine stage for arm64. Layers are cached in the GitHub
Actions cache.

Actions are pinned to a commit and base images to a digest, with the version
beside them; Dependabot updates both.

The package is linked to this (public) repository and is **public**: anyone
can `docker pull ghcr.io/nutmos/expensetrackr:latest` without logging in.
Visibility is managed in the package settings (your profile → Packages →
`expensetrackr` → Package settings), not by the workflow.

## Branch cleanup (CI)

[`.github/workflows/cleanup-branch.yml`](../.github/workflows/cleanup-branch.yml)
deletes a pull request's branch when the pull request is **merged**. It keeps
the branch when the pull request was closed without merging, when the branch
is in a fork, is the default or a protected branch, or is the base of another
open pull request. A branch that is already gone is not an error. It uses the
built-in `GITHUB_TOKEN` (`contents: write`); no secrets are needed.

## Code layout

Paths are relative to the repo root (the module root).

```
cmd/server/main.go                 entry point: flags, open DB, HTTP server, posting job, graceful shutdown
pkg/money/                         exact amounts: decimal string <-> integer minor units
  amount.go                        ParseAmount (> 0), ParseNonNegative (>= 0), ParseSigned, FormatAmount
  big.go                           FormatBigAmount, RescaleMinor (arbitrary-precision sums)
  currency.go                      ISO 4217 codes -> minor-unit digits
  decimal.go                       DecimalInput (JSON string or number, kept as text)
pkg/validate/                      ValidationError (422) and RequestError (400)
pkg/helper/                        small shared helpers with no project deps (WithSearchPath, Normalize, EnvOr)
pkg/transaction/                   transaction domain model + validation (no I/O)
  transaction.go                   Transaction, CreateInput, Validate, ParseTimestamp
  transfer.go                      ConvertTransfer: cross-currency fields of a transfer (rate lookup injected)
  input.go                         Transaction.Input (stored record -> CreateInput)
pkg/category/                      category domain model (Type expense|income, Input, Validate)
pkg/user/                          user profile model: Input, Validate, ApplyPatch, Preferences (typed JSON settings), Identity
pkg/balance/                       balance domain model + per-type validation (no I/O)
  balance.go                       Type, Balance, Input, Validate, ComputeTotals
pkg/report/                        reports (no I/O): Catalog, BuildIncomeExpense, BuildAssetsLiabilities, BuildBalanceTransactions, BuildBalanceMovement, BuildMovementProjection, BuildBudgets (docs/reports.md)
pkg/posting/                       shared by handlers and the server's background work (no SQL, no gin)
  posting.go                       Attach (resolve balances, category, exchange rate), Poster.Post (post a planned transaction)
  job.go                           Job: posts due automatic planned transactions every minute, with retry backoff
pkg/store/                         persistence (Postgres via pgx, database/sql)
  store.go                         Store, Open, Close; errors shared by every table (ErrNotFound, ErrVersionConflict, ...), WriteOptions
  transactions.go                  table "transactions": Create, List, Get(ByUID), UpdateWith, DeleteWith
  effects.go                       applyBalanceEffects: move balances for a transaction write (same DB transaction)
  scale.go                         currentScale: stored amounts -> the decimals their currency has in this build, on read
  reports.go                       SumFlows: aggregate income / expense rows for the income & expense report
  balances.go                      table "balances": CreateBalance, ListBalances, GetBalance, UpdateBalance(With), DeleteBalance(With)
  adjustments.go                   balance_adjustment transactions recorded by manual balance edits
  beginning_balance.go             beginning_balance transactions: recorded with each balance, kept its earliest transaction
  categories.go                    table "user_categories" (one JSON row per user): CreateCategory, ListCategories, GetCategoryByUID, UpdateCategory, DeleteCategory
  users.go                         tables "users", "user_identities": CreateUser, ListUsers, GetUserByUID, UpdateUser, DeleteUser, SetPasswordHash, CreateIdentity, ListIdentities, FindUserByIdentity
  schema.go                        baseline schema (v1): every table and index
  migrate.go                       schema versioning (schema_migrations + advisory lock), migration list, how to add one
  pgerr.go                         Postgres error codes and constraint names -> store errors
  storetest/                       per-test Postgres schema for tests (storetest.Open / URL)
  store_test.go                    fresh DB gets the baseline; reopen is a no-op; newer databases are refused untouched
pkg/api/                           Gin routes and handlers
  api.go                           router setup + shared helpers
  transactions.go                  /api/transactions routes (parseListFilter for the list query)
  exchange.go                      exchange-rate lookups (cache, bulk memo), GET /api/exchange-rates
  balances.go                      /api/balances routes
  reports.go                       /api/reports routes (catalog, income-expense, assets-liabilities, balance-transactions, balance-movement, budgets)
  logging.go                       X-Request-ID and the per-request slog logger (request_id, method, path)
  version.go                       optimistic locking: If-Match / "version", ETag, 428 / 409
  categories.go                    /api/categories routes
  users.go                         /api/users routes (+ read-only /identities)
  pages.go                         web page routes (list / new / edit paths → index.html)
  *_test.go                        handler tests (throwaway DB per test)
pkg/mcp/                           MCP server over stdio, a client of the HTTP API (docs/mcp.md)
  server.go                        JSON-RPC 2.0 loop: initialize, ping, tools/list, tools/call
  client.go                        HTTP client (Bearer token, If-Match, API errors with hints)
  tools.go                         the tools: list balances / categories / transactions, get, create, update (partial), delete
pkg/web/embed.go                   embeds web/static into the binary
pkg/web/static/                    index.html (all views), style.css; app.js is built here by `make web`
pkg/web/src/                       the page's TypeScript (see "Web page code"): main.ts (entry point),
                                   api.ts (API types)
  lib/                             shared by the pages: router.ts, request.ts, dom.ts, forms.ts, dates.ts, decimal.ts, ...
  widgets/                         combobox.ts, multiselect.ts, calculator.ts, row-menu.ts, ...
  pages/                           auth.ts, transactions/ (list/ and form/), balances/, categories.ts, settings.ts,
                                   reports/ (one module per report, plus the charts)
pkg/web/vendor/fraction.js/        vendored fraction.js 5.3.4 (MIT; see VENDOR.md)
pkg/apidoc/                        the API description, embedded into the binary
  openapi.yaml                     hand-written OpenAPI 3.0 spec (the source of truth for the docs)
  apidoc.go                        serves GET /api/openapi.yaml, /api/openapi.json and /swagger/
  swagger-ui/                      vendored swagger-ui-dist 5.33.1 (Apache-2.0; see VENDOR.md)
```
