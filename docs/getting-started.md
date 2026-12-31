# Getting started

[← Back to the README](../README.md) · [All docs](README.md)

What you need, how to run expensetrackr (in Docker or from source), its
flags, and the local Postgres used for development.

> **Warning: local data created with Postgres 19 does not open with
> Postgres 18.** `compose.yaml` named Postgres 19 for a while and is back on
> 18. If `make up` or `make db-up` now fails, do **not** run `make db-reset`:
> it deletes the data. Follow
> [Data created with Postgres 19](#data-created-with-postgres-19) first.

## Requirements

- Go 1.26+ (`go.mod` sets the minimum `go 1.26.0` and the toolchain
  `go1.27.5`, which CI installs through `actions/setup-go`). Keep your local Go on the latest patch release:
  `make vulncheck` reports standard-library vulnerabilities of the Go you build
  with
- No CGO (`CGO_ENABLED=0` works)
- GNU make (optional; the targets are thin wrappers around `go` commands)
- Postgres 18 (16+ should work). For development, Docker with Compose v2 runs
  it for you (see [Local Postgres](#local-postgres))

## Run

### Run with Docker Compose (everything in containers)

The quickest way to run it locally: the server is built from the
`Dockerfile` and started with Postgres by `compose.yaml`. Only Docker (with
Compose v2) is needed; no local Go.

```bash
make up                          # build + start server and Postgres, wait until healthy
                                 # -> http://127.0.0.1:8080 (EXPENSE_PORT=18080 make up for another port)
make logs                        # follow the server's logs
make down                        # stop both; data is kept in the "pgdata" volume
make db-reset                    # stop both and DELETE all local data
```

(`docker compose up -d --build --wait` and `docker compose down` do the same.)
Run `make up` again after changing code: it rebuilds the image and replaces
the server container. Both ports are published on `127.0.0.1` only. The
image runs the server as a non-root user, health-checks `GET /api/healthz`
and creates or upgrades the schema on start.
`GET /api/readyz` also checks the database and reports the commit the server
was built from ([docs/api.md](api.md#readiness-and-version)). For agents, the
[expensetrackr-run-server](../skills/expensetrackr-run-server/SKILL.md) skill
wraps these steps with checks.

### Run the published image

Every commit on `main` that passes CI is published to GitHub Packages as
**`ghcr.io/nutmos/expensetrackr`** (tags `latest` and `sha-<commit>`, for
`linux/amd64` and `linux/arm64`) by
[`.github/workflows/release.yml`](../.github/workflows/release.yml).
It is the same image `make up` builds locally. To run it against the local
Postgres:

```bash
make db-up                       # Postgres from compose.yaml
docker run --rm --network expensetrackr_default -p 127.0.0.1:8080:8080 \
  -e EXPENSE_DATABASE_URL='postgres://expense:expense@db:5432/expense?sslmode=disable' \
  ghcr.io/nutmos/expensetrackr:latest
```

Point `EXPENSE_DATABASE_URL` at any Postgres to run it elsewhere. Pin
`sha-<commit>` instead of `latest` for a fixed version.

### Run from source

```bash
cd /workspace/expense-service    # repo root
make db-up                       # start the local Postgres (Docker) and wait until ready
make run                         # build bin/expense-server, serve http://127.0.0.1:8080

# the same with plain go commands
export EXPENSE_DATABASE_URL='postgres://expense:expense@127.0.0.1:5432/expense?sslmode=disable'
make web                         # build the web page's scripts first (needs no Node)
CGO_ENABLED=0 go build -o bin/expense-server ./cmd/server
./bin/expense-server -addr 127.0.0.1:8080

# or straight from source (EXPENSE_DATABASE_URL set and `make web` run as above)
go run ./cmd/server
```

`make run` takes overrides: `make run ADDR=127.0.0.1:9090`, and uses the
local development database unless `EXPENSE_DATABASE_URL` is already set.
On start the server creates or upgrades the schema (see
[Database schema](data-model.md#database-schema)).

| Flag    | Env var        | Default            | Notes                                       |
|---------|----------------|--------------------|---------------------------------------------|
| `-addr` | `EXPENSE_ADDR` | `127.0.0.1:8080`   | Keep on 127.0.0.1 unless it is behind TLS (`:8080` would expose it on all interfaces) |
| `-database-url` | `EXPENSE_DATABASE_URL` | none (required) | Postgres URL (`postgres://user:pass@host:5432/db?sslmode=…`) or key=value string. The server exits with a clear message if it is missing or unreachable; the password is never logged |
| `-fx-url` | `EXPENSE_FX_URL` | `https://api.frankfurter.dev/v1` | Frankfurter exchange-rate API for cross-currency transfers ([docs/exchange-rates.md](exchange-rates.md)) |
| `-fx-fallback-url` | `EXPENSE_FX_FALLBACK_URL` | `https://cdn.jsdelivr.net/npm/@fawazahmed0/currency-api` | currency-api, asked for currencies the ECB does not publish; empty turns it off ([docs/exchange-rates.md](exchange-rates.md#rate-sources)) |
| `-trusted-proxies` | `EXPENSE_TRUSTED_PROXIES` | (none) | Comma-separated IPs/CIDR ranges of reverse proxies (e.g. Caddy) whose `X-Real-IP`/`X-Forwarded-For` and `X-Forwarded-Proto` headers are believed, for the client address (login throttling), the session cookie's `Secure` flag and the `Strict-Transport-Security` header ([docs/deploy.md](deploy.md)) |

Set `GIN_MODE=release` to silence Gin's debug output.

Run in the background (from the repo root):

```bash
make build
EXPENSE_DATABASE_URL='postgres://…' nohup ./bin/expense-server > server.log 2>&1 &
```

Open http://127.0.0.1:8080/ for the web page, and
http://127.0.0.1:8080/swagger/ for the API documentation (Swagger UI).
The web page header links there too. The raw spec is at
http://127.0.0.1:8080/api/openapi.yaml (YAML) and
http://127.0.0.1:8080/api/openapi.json (JSON).

## Local Postgres

`compose.yaml` runs Postgres 18 for development and tests:

```bash
make db-up        # start it (needs Docker running) and wait until ready
make db-psql      # psql on the development database
make db-down      # stop it; data stays in the "pgdata" volume
make db-reset     # stop it and delete all local data
```

(See the warning at the top before `make db-reset` if `db-up` fails.)

It creates two databases, both owned by user `expense` (password `expense`,
local only, port bound to `127.0.0.1`):

| Database       | URL (exported by the Makefile)                                               | Used for |
|----------------|------------------------------------------------------------------------------|----------|
| `expense`      | `EXPENSE_DATABASE_URL` = `postgres://expense:expense@127.0.0.1:5432/expense?sslmode=disable` | running the app |
| `expense_test` | `EXPENSE_TEST_DATABASE_URL` = `postgres://expense:expense@127.0.0.1:5432/expense_test?sslmode=disable` | `make test` |

Set `PG_PORT` (e.g. `make db-up PG_PORT=55432`) if port 5432 is taken, or
set the two URLs yourself to use another Postgres server. CI runs the same
`postgres:18.6-alpine` image as a service for the test jobs, and production
runs it too; `make versions-check` fails if `compose.yaml`, the workflows and
`deploy/lightsail/deploy.sh` name different versions.

### Data created with Postgres 19

This applies if `make db-up` or `make up` fails and `docker compose logs db`
says there is PostgreSQL data in `/var/lib/postgresql/19/docker`. Postgres
cannot read the data of a newer major version, so copy it out with 19 and load
it into 18. Nothing below deletes the old data. Run it from the repo root, in
this order, and stop if a step fails.

```bash
# 1. Stop the stack. The data stays in the volume.
make down

# 2. Start Postgres 19 on that volume, on its own, and wait until it answers
#    "accepting connections" (run the second command again until it does).
docker run -d --name expense-pg19 -v expensetrackr_pgdata:/var/lib/postgresql postgres:19.0-alpine
docker exec expense-pg19 pg_isready -h 127.0.0.1 -U expense

# 3. Dump the development database to a file outside the repository that only
#    you can read. The last lines must say "PostgreSQL database dump complete".
(umask 077 && docker exec expense-pg19 pg_dump -U expense expense > ~/expense-pg19.sql)
tail -n 5 ~/expense-pg19.sql

# 4. Stop Postgres 19.
docker stop expense-pg19 && docker rm expense-pg19

# 5. Rename the 19 data directory, so that Postgres 18 starts beside it.
docker run --rm -v expensetrackr_pgdata:/var/lib/postgresql postgres:18.6-alpine \
  mv /var/lib/postgresql/19/docker /var/lib/postgresql/19/set-aside

# 6. Start Postgres 18 (only the database, not the server) and load the dump.
#    It is all or nothing: on an error, nothing is loaded.
make db-up
docker compose exec -T db psql -U expense -d expense -q -v ON_ERROR_STOP=1 --single-transaction < ~/expense-pg19.sql

# 7. Start the server and check your data at http://127.0.0.1:8080.
make up
```

- Postgres does not promise that a dump made by 19 loads into 18. If 18 rejects
  a line, nothing is loaded: keep the dump and the old data, and edit that line
  out of a copy of the dump.
- If the restore says that something `already exists`, the server ran on 18
  before the dump was loaded and created empty tables. If you have entered
  nothing since that you want to keep, empty the database and repeat the
  restore. `dropdb` deletes what is in the 18 database, not the 19 data or the
  dump:

  ```bash
  docker compose stop app
  docker compose exec db dropdb -U expense expense
  docker compose exec db createdb -U expense expense
  ```

- Only the `expense` database is copied. `expense_test` holds nothing worth
  keeping and is created again. Dump any database you added yourself in step 3
  too.
- The old data stays in the volume, in `19/set-aside`, until `make db-reset`.
  Keep it, and `~/expense-pg19.sql`, until you have checked your data.
