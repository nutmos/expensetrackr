#!/usr/bin/env bash
# Tests the server image against a real Postgres (issue #437). Needs Docker,
# curl and jq; run from anywhere:
#
#   image-test.sh smoke IMAGE     starts, becomes healthy, serves the page and
#                                 lets the first account register and log in
#   image-test.sh upgrade IMAGE   the published image creates an account and
#                                 data, then IMAGE starts on that database
#
# `make image-test` builds the image and runs both.
#
# UPGRADE_FROM is the image to upgrade from. Unset, it is the published
# :latest, and a failed pull fails the test: skipping would let a broken
# upgrade merge. Set, an image already on this machine is used as it is.
#
# Containers and the network get names of this run's own and are removed again.
# The database lives in memory, so no volume is created or touched. The
# responses saved for comparison stay in a temporary directory.
set -euo pipefail

PUBLISHED=ghcr.io/nutmos/expensetrackr:latest
ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
# The Postgres that production runs.
PG_IMAGE=$(sed -n 's/^PG_IMAGE=//p' "$ROOT/deploy/lightsail/deploy.sh")
[[ -n $PG_IMAGE ]] || { echo "FAIL: no PG_IMAGE= line in deploy/lightsail/deploy.sh" >&2; exit 1; }

MODE=${1:-}
IMAGE=${2:-}
[[ ($MODE == smoke || $MODE == upgrade) && -n $IMAGE ]] || { echo "usage: $0 smoke|upgrade IMAGE" >&2; exit 2; }

RUN=etr-image-test-$$
NET=$RUN
DB=$RUN-db
APP=$RUN-app
TMP=$(mktemp -d)
BASE=

fail() {
  echo "FAIL $MODE: $*" >&2
  if docker container inspect "$APP" >/dev/null 2>&1; then
    echo "--- app logs" >&2
    docker logs --tail 50 "$APP" >&2 || true
  fi
  exit 1
}

cleanup() {
  docker rm -f -v "$APP" "$DB" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
}
trap cleanup EXIT

wait_healthy() { # container, seconds
  local deadline=$((SECONDS + $2)) state
  while ((SECONDS < deadline)); do
    state=$(docker inspect -f '{{.State.Status}} {{.State.Health.Status}}' "$1") || return 1
    [[ $state == "running healthy" ]] && return 0
    [[ $state == exited* ]] && return 1
    sleep 1
  done
  return 1
}

start_db() {
  docker network create "$NET" >/dev/null
  # -h 127.0.0.1: while Postgres initialises it listens on its socket only.
  docker run -d --name "$DB" --network "$NET" --tmpfs /var/lib/postgresql \
    -e POSTGRES_USER=expense -e POSTGRES_PASSWORD=expense -e POSTGRES_DB=expense \
    --health-cmd "pg_isready -h 127.0.0.1 -U expense -d expense" \
    --health-interval 1s --health-timeout 3s --health-retries 60 \
    "$PG_IMAGE" >/dev/null
  wait_healthy "$DB" 90 || fail "Postgres did not become healthy"
}

# Healthy by the image's own HEALTHCHECK, which is what deploy.sh waits for.
start_app() { # image
  docker rm -f "$APP" >/dev/null 2>&1 || true
  docker run -d --name "$APP" --network "$NET" -p 127.0.0.1::8080 \
    -e EXPENSE_DATABASE_URL="postgres://expense:expense@$DB:5432/expense?sslmode=disable" \
    "$1" >/dev/null
  wait_healthy "$APP" 90 || fail "$1 did not become healthy"
  BASE=http://$(docker port "$APP" 8080/tcp | head -n 1)
}

req() { # method, path, [JSON body]; prints the response, fails unless 2xx
  local body=()
  [[ $# -lt 3 ]] || body=(-H 'Content-Type: application/json' --data "$3")
  curl -sS --fail-with-body --noproxy '*' --max-time 20 -X "$1" \
    -b "$TMP/cookies" -c "$TMP/cookies" "${body[@]}" "$BASE$2"
}

CREDENTIALS='{"username":"imagetest","password":"image-test-password-1"}'

log_in() {
  : >"$TMP/cookies"
  req POST /api/auth/login "$CREDENTIALS" >/dev/null || fail "cannot log in"
}

smoke() {
  start_db
  start_app "$IMAGE"
  [[ $(req GET /api/healthz | jq -r .status) == ok ]] || fail "/api/healthz"
  # The page and its script, which is built into the image.
  req GET / >"$TMP/index.html" || fail "the web page is not served"
  grep -q '/static/app\.js' "$TMP/index.html" || fail "the web page does not load app.js"
  req GET /static/app.js >"$TMP/app.js" || fail "/static/app.js is missing"
  [[ -s $TMP/app.js ]] || fail "/static/app.js is empty"
  req POST /api/auth/register "$CREDENTIALS" >/dev/null || fail "cannot register the first account"
  log_in
  [[ $(req GET /api/auth/me | jq -r .username) == imagetest ]] || fail "/api/auth/me"
  echo "PASS smoke: $IMAGE is healthy, serves the page and logs in"
}

# What an upgrade must not change. Only the fields named here are compared, so
# a new version may add others.
snapshot() {
  req GET /api/balances | jq -S '[.balances[] | {uid,name,type,currency,balance,debt,limit}] | sort_by(.uid)' || fail "cannot read the balances"
  req GET /api/categories | jq -S '[.categories[] | {uid,name,type}] | sort_by(.uid)' || fail "cannot read the categories"
  req GET /api/transactions | jq -S '[.transactions[] | {uid,type,amount,currency,balance_uid,to_balance_uid,category_uid,note}] | sort_by(.uid)' || fail "cannot read the transactions"
}

add() { # path, JSON body; prints the new record's uid
  local out
  out=$(req POST "$1" "$2") || fail "POST $1: $out"
  jq -er .uid <<<"$out" || fail "POST $1 returned no uid"
}

upgrade() {
  local old=${UPGRADE_FROM:-}
  if [[ -z $old ]] || ! docker image inspect "$old" >/dev/null 2>&1; then
    old=${old:-$PUBLISHED}
    local try
    for try in 1 2 3; do
      docker pull -q "$old" >/dev/null && break
      [[ $try != 3 ]] || fail "cannot pull $old, so the upgrade was NOT tested. Re-run the job when the registry answers, or set UPGRADE_FROM to a local image"
      sleep $((try * 5))
    done
  fi

  start_db
  start_app "$old"
  req POST /api/auth/register "$CREDENTIALS" >/dev/null || fail "cannot register on $old"
  log_in
  local food cash savings card
  food=$(add /api/categories '{"name":"Upgrade food","type":"expense"}')
  cash=$(add /api/balances '{"name":"Cash","type":"payment_account","currency":"USD","balance":"1000.00"}')
  savings=$(add /api/balances '{"name":"Savings","type":"payment_account","currency":"USD","balance":"50.00"}')
  card=$(add /api/balances '{"name":"Card","type":"credit_card","currency":"USD","debt":"20.00","limit":"500.00"}')
  add /api/transactions "{\"spent_at\":\"2026-01-15T12:00:00Z\",\"type\":\"expense\",\"amount\":\"12.34\",\"currency\":\"USD\",\"balance_uid\":\"$cash\",\"category_uid\":\"$food\",\"note\":\"lunch\"}" >/dev/null
  add /api/transactions "{\"spent_at\":\"2026-01-15T12:00:00Z\",\"type\":\"expense\",\"amount\":\"5.00\",\"currency\":\"USD\",\"balance_uid\":\"$card\",\"category_uid\":\"$food\",\"note\":\"on the card\"}" >/dev/null
  add /api/transactions "{\"spent_at\":\"2026-01-15T12:00:00Z\",\"type\":\"transfer\",\"amount\":\"100.00\",\"currency\":\"USD\",\"balance_uid\":\"$cash\",\"to_balance_uid\":\"$savings\",\"to_amount\":\"100.00\"}" >/dev/null
  snapshot >"$TMP/before"
  grep -q '"lunch"' "$TMP/before" || fail "the data was not created on $old"

  docker stop -t 15 "$APP" >/dev/null
  start_app "$IMAGE"
  log_in
  snapshot >"$TMP/after"
  diff -u "$TMP/before" "$TMP/after" >&2 || fail "the data changed in the upgrade"
  # And the upgraded database still takes writes.
  add /api/transactions "{\"spent_at\":\"2026-01-15T12:00:00Z\",\"type\":\"expense\",\"amount\":\"1.00\",\"currency\":\"USD\",\"balance_uid\":\"$cash\",\"category_uid\":\"$food\",\"note\":\"after\"}" >/dev/null
  echo "PASS upgrade: $old -> $IMAGE keeps the account and its data"
}

"$MODE"
