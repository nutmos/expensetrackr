#!/usr/bin/env bash
# Deploys expensetrackr on the Lightsail instance. Run on the instance by
# .github/workflows/deploy.yml (over SSH, as ec2-user), from ~/expensetrackr:
#
#   IMAGE=ghcr.io/nutmos/expensetrackr:sha-abc1234 SITE_ADDRESS=1.2.3.4 ./deploy.sh
#
# With --detach (what the workflow uses) the deploy runs in the background and
# this command only follows its log, logs/deploy-<time>.log. If the SSH
# connection drops, the deploy still finishes.
#
# Optional, for a domain proxied by Cloudflare (orange cloud, docs/deploy.md):
#
#   CLOUDFLARE=true     trust CF-Connecting-IP from Cloudflare's IP ranges
#                       (real visitor address in the app) and refuse
#                       connections that do not come through Cloudflare
#   CF_ORIGIN_CERT      PEM certificate and key of a Cloudflare Origin CA
#   CF_ORIGIN_KEY       certificate; served instead of a Let's Encrypt one
#                       (Cloudflare SSL/TLS mode "Full (strict)")
#
# Three containers on one Docker network, no compose needed:
#
#   expensetrackr-db     postgres, data in the "expensetrackr-pgdata" volume
#   expensetrackr-app    the server (port 8080, not published on the host)
#   expensetrackr-caddy  HTTPS on :443 (and :80 for redirects/ACME), proxies to app
#
# The Postgres password is generated on the first run and kept in .env
# (mode 600) next to this script.
#
# This script's output is shown in the workflow log, which is public. Container
# logs hold visitor addresses and request URLs, and database errors can quote
# data, so both go to files in logs/ (readable by the deploy user only) and
# only their paths are printed.
#
# Before the new image starts, the database is dumped to backups/ (kept by
# number and age, see KEEP_BACKUPS; backup.sh makes the nightly ones). If the
# new app container does not become healthy, or the script is stopped before
# that, the last healthy image is started again and the script fails; if the new
# image had already migrated the database, which the previous one could not
# open, the dump is restored first. A new Caddy configuration is checked before
# anything is stopped, and the last working one
# comes back if the site does not answer with it. After a successful deploy only
# the running and the previous healthy app image are kept.
#
# The database container is created again, keeping its data, when PG_IMAGE or
# the log limit differs from what it was created with. A new Postgres major
# version is refused. See docs/deploy.md.
set -euo pipefail

: "${IMAGE:?IMAGE is required, e.g. ghcr.io/owner/repo:sha-abc1234}"
: "${SITE_ADDRESS:?SITE_ADDRESS is required (domain name or public IP)}"

CLOUDFLARE=${CLOUDFLARE:-false}
[[ $CLOUDFLARE == true || $CLOUDFLARE == false ]] || { echo "CLOUDFLARE must be true or false, not '$CLOUDFLARE'" >&2; exit 1; }
if [[ -n "${CF_ORIGIN_CERT:-}" && -z "${CF_ORIGIN_KEY:-}" ]] || [[ -z "${CF_ORIGIN_CERT:-}" && -n "${CF_ORIGIN_KEY:-}" ]]; then
  echo "CF_ORIGIN_CERT and CF_ORIGIN_KEY go together; set both or neither" >&2
  exit 1
fi

cd "$(dirname "$0")"

NET=expensetrackr
DB=expensetrackr-db
APP=expensetrackr-app
CADDY=expensetrackr-caddy
PG_IMAGE=postgres:18.6-alpine
PG_VOLUME=expensetrackr-pgdata
# The previous database container, kept until the new one is known to work.
DB_OLD=expensetrackr-db-previous
# Its name from then on, until it is removed: never gone back to.
DB_REPLACED=expensetrackr-db-replaced
# Container logs are on the same disk as the database. The driver is named
# because the limits are options of this one.
LOG_OPTS=(--log-driver json-file --log-opt max-size=10m --log-opt max-file=3)
CADDY_IMAGE=caddy:2.10.2-alpine
# Dumps made before a deploy: the newest KEEP_BACKUPS always, and those of the
# last KEEP_BACKUP_DAYS days up to MAX_BACKUPS in all, so that a day of many
# deploys (there have been 15) does not push out the days before it and cannot
# fill the disk. backup.sh looks after the nightly ones.
KEEP_BACKUPS=5
KEEP_BACKUP_DAYS=7
MAX_BACKUPS=40
KEEP_LOGS=10
KEEP_FAILED_LOGS=30 # one failed deploy can write several
# Local tag of the last image that was healthy: what a rollback starts. A tag,
# because the app container is gone after an interrupted deploy, and because
# tags like "latest" move to the new image when it is pulled.
LAST_GOOD=expensetrackr:last-good
# The healthy image before that one, kept to go back to by hand.
PREVIOUS_GOOD=expensetrackr:previous

# shellcheck disable=SC2032,SC2033 # "sudo docker" is the real command
docker() { sudo docker "$@"; }

if [[ "${1:-}" == --detach ]]; then
  install -d -m 700 logs
  LOG=logs/deploy-$(date -u +%Y%m%dT%H%M%SZ)-$$.log
  # A session of its own, and no pipe to this shell: neither a hangup nor a
  # closed connection reaches it. Not "setsid --fork": "wait" below needs the
  # deploy to be this shell's child to get its exit status.
  ( umask 077; : > "$LOG" )
  setsid ./deploy.sh < /dev/null >> "$LOG" 2>&1 &
  echo "==> Deploy log on the instance: $PWD/$LOG"
  tail -n +1 -f --pid=$! "$LOG"
  wait $!
  exit
fi

# Read before waiting below: the next deploy's files can replace it while this
# one runs, and they belong to the next deploy's script and settings.
CADDYFILE=$(<Caddyfile)

# One deploy at a time. The workflow's concurrency group is not enough: a
# deploy whose connection dropped is still running when its job has ended.
exec 9> .deploy.lock
if ! flock -n 9; then
  echo "==> Waiting for the running deploy to finish"
  flock -w 900 9 || { echo "Another deploy is still running; nothing was changed" >&2; exit 1; }
fi

# --- Docker -----------------------------------------------------------------
if ! type -P docker >/dev/null 2>&1; then
  echo "==> Installing Docker"
  if command -v dnf >/dev/null 2>&1; then
    sudo dnf install -y docker
  elif command -v apt-get >/dev/null 2>&1; then
    sudo apt-get update -y && sudo apt-get install -y docker.io
  else
    echo "No dnf or apt-get; install Docker on the instance first." >&2
    exit 1
  fi
fi
sudo systemctl enable --now docker

# --- Secrets ----------------------------------------------------------------
if [[ ! -f .env ]]; then
  echo "==> Generating database password (.env)"
  umask 077
  echo "POSTGRES_PASSWORD=$(head -c 32 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32)" > .env
fi
# shellcheck disable=SC1091
source .env

# --- Registry login (ghcr.io, short-lived token from the workflow) ----------
if [[ -n "${GHCR_TOKEN:-}" ]]; then
  echo "$GHCR_TOKEN" | docker login ghcr.io -u "${GHCR_USER:-github}" --password-stdin >/dev/null
fi

# The first deploy with this script, or the first install: no image is marked
# yet, so take the running one. Before the pull, which can move its tag.
if ! docker image inspect "$LAST_GOOD" >/dev/null 2>&1 && docker container inspect "$APP" >/dev/null 2>&1; then
  docker tag "$(docker inspect -f '{{.Image}}' "$APP")" "$LAST_GOOD"
fi

echo "==> Pulling $IMAGE"
docker pull "$IMAGE"
docker pull -q "$PG_IMAGE" >/dev/null
docker pull -q "$CADDY_IMAGE" >/dev/null
[[ -n "${GHCR_TOKEN:-}" ]] && docker logout ghcr.io >/dev/null || true

# --- Private logs -----------------------------------------------------------
# Prints the name of a new file, readable by the deploy user only, for output
# that must not reach the public log. The newest KEEP_FAILED_LOGS are kept.
private_file() { # what
  local file
  install -d -m 700 logs
  file=logs/failed-$(date -u +%Y%m%dT%H%M%SZ)-$$-$1.log
  ( umask 077; : > "$file" )
  find logs -maxdepth 1 -name 'failed-*.log' ! -path "$file" | sort | head -n "-$((KEEP_FAILED_LOGS - 1))" | xargs -r rm -f
  echo "$file"
}

# Saves a container's log; sets SAVED to the file.
SAVED=
save_logs() { # container
  SAVED=
  docker container inspect "$1" >/dev/null 2>&1 || return 0
  SAVED=$(private_file "$1") || return 0
  docker logs --tail 2000 "$1" > "$SAVED" 2>&1 || true
  echo "    Log of $1 (on the instance): $PWD/$SAVED" >&2
}

# Saves the app's log and prints only why the server gave up: the kind of
# startup error and its numbers, never the message, which may quote data.
save_app_logs() {
  local line
  save_logs "$APP"
  [[ -n $SAVED ]] || return 0
  line=$(grep -E '^[0-9/]+ [0-9:]+ (open store|listen|-trusted-proxies|no database)' "$SAVED" | tail -n 1) || line=
  if [[ -z $line ]]; then
    echo "    No known server startup error in it" >&2
    return 0
  fi
  line=$(grep -oE '^[0-9/]+ [0-9:]+ (open store|listen|-trusted-proxies|no database)|migration [0-9]+|database schema version [0-9]+ is newer than this binary supports \([0-9]+\)|\(SQLSTATE [0-9A-Z]{5}\)' <<< "$line" | tr '\n' ' ')
  echo "    Server startup error: $line" >&2
}

# --- Postgres ---------------------------------------------------------------
create_db() {
  docker run -d --name "$DB" --network "$NET" --restart unless-stopped "${LOG_OPTS[@]}" \
    -e POSTGRES_USER=expense \
    -e POSTGRES_PASSWORD="$POSTGRES_PASSWORD" \
    -e POSTGRES_DB=expense \
    -v "$PG_VOLUME":/var/lib/postgresql \
    --health-cmd "pg_isready -U expense -d expense" \
    --health-interval 2s --health-timeout 3s --health-retries 30 \
    "$PG_IMAGE" >/dev/null
}

wait_healthy() { # name, timeout seconds
  local name=$1 deadline=$((SECONDS + $2)) status
  while (( SECONDS < deadline )); do
    status=$(docker inspect -f '{{.State.Health.Status}}' "$name" 2>/dev/null || echo missing)
    [[ $status == healthy ]] && return 0
    [[ $status == missing ]] && return 1
    sleep 2
  done
  return 1
}

psql_db() { # database, psql arguments...
  local db=$1; shift
  docker exec "$DB" psql -U expense -d "$db" -v ON_ERROR_STOP=1 -qtAX "$@"
}

# Schema version of the database; empty when no server has set it up yet.
schema_version() {
  local exists
  exists=$(psql_db expense -c "SELECT to_regclass('public.schema_migrations') IS NOT NULL") || return 1
  [[ $exists == t ]] || return 0
  psql_db expense -c "SELECT max(version) FROM schema_migrations"
}

# Goes back to the previous database container if it was set aside, and starts
# the database. Works from wherever swap_db stopped. The two containers share
# the data directory, so the new one is gone before the old one starts.
swap_db_back() {
  if docker container inspect "$DB_OLD" >/dev/null 2>&1; then
    echo "==> Going back to the previous database container" >&2
    if docker container inspect "$DB" >/dev/null 2>&1; then
      save_logs "$DB"
      docker stop -t 30 "$DB" >/dev/null || return 1
      docker rm -f "$DB" >/dev/null || return 1
    fi
    docker rename "$DB_OLD" "$DB" || return 1
  fi
  docker start "$DB" >/dev/null && wait_healthy "$DB" 90
}

# Left over from a replacement that worked.
if docker container inspect "$DB_REPLACED" >/dev/null 2>&1; then
  docker rm "$DB_REPLACED" >/dev/null || echo "warning: could not remove the old database container $DB_REPLACED; remove it by hand" >&2
fi

# A deploy that was killed, or an instance that restarted, while the database
# container was being replaced. The previous one is known to work.
if docker container inspect "$DB_OLD" >/dev/null 2>&1; then
  swap_db_back || { echo "The database did not start; see docs/deploy.md" >&2; exit 1; }
fi

# A new major version cannot read the data of the old one. The official images
# would even start an empty database next to it. Refused here, before anything
# is changed.
new_pg_major() {
  docker run --rm --network none --entrypoint postgres "$PG_IMAGE" --version |
    sed -n 's/^postgres (PostgreSQL) \([0-9][0-9]*\).*/\1/p'
}
refuse_major() { # major version of the data
  local new
  new=$(new_pg_major) || new=
  [[ -n $new ]] || { echo "Cannot tell the Postgres version of $PG_IMAGE; nothing was changed" >&2; exit 1; }
  if ! grep -qxF "$new" <<< "$1"; then
    echo "The database is Postgres ${1//$'\n'/ and } and $PG_IMAGE is Postgres $new. A new major version needs a planned dump and restore (docs/deploy.md, \"Postgres versions\"); nothing was changed" >&2
    exit 1
  fi
}

# Whether the running container has to be created again. Only these are
# compared, so that a deploy does not replace it for no reason.
RECREATE_DB=false
if docker container inspect "$DB" >/dev/null 2>&1; then
  docker start "$DB" >/dev/null
  wait_healthy "$DB" 90 || { echo "Postgres did not become healthy" >&2; save_logs "$DB"; exit 1; }
  CREATED_WITH=$(docker inspect -f '{{.Config.Image}}|{{.HostConfig.LogConfig.Type}}|{{index .HostConfig.LogConfig.Config "max-size"}}|{{index .HostConfig.LogConfig.Config "max-file"}}' "$DB")
  if [[ $CREATED_WITH != "$PG_IMAGE|json-file|10m|3" ]]; then
    NUM=$(psql_db postgres -c "SHOW server_version_num") || { echo "Cannot read the Postgres version; nothing was changed" >&2; exit 1; }
    refuse_major "$((NUM / 10000))"
    if docker container inspect "$DB_REPLACED" >/dev/null 2>&1; then
      echo "The database container has to be replaced, but $DB_REPLACED from the last time could not be removed; nothing was changed" >&2
      exit 1
    fi
    RECREATE_DB=true
  fi
elif docker volume inspect "$PG_VOLUME" >/dev/null 2>&1; then
  # No container to ask: read the version files in the data volume.
  DATA_MAJORS=$(docker run --rm --network none -v "$PG_VOLUME":/pgdata:ro --entrypoint sh "$PG_IMAGE" \
    -c 'cat /pgdata/*/docker/PG_VERSION 2>/dev/null || true')
  [[ -z $DATA_MAJORS ]] || refuse_major "$DATA_MAJORS"
fi

docker network inspect "$NET" >/dev/null 2>&1 || docker network create "$NET" >/dev/null
# The app believes X-Real-IP / X-Forwarded-Proto only from this network,
# i.e. from Caddy (EXPENSE_TRUSTED_PROXIES).
NET_SUBNETS=$(docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}},{{end}}' "$NET")
NET_SUBNETS=${NET_SUBNETS%,}
[[ -n $NET_SUBNETS ]] || { echo "Docker network $NET has no subnet" >&2; exit 1; }

if ! docker container inspect "$DB" >/dev/null 2>&1; then
  echo "==> Starting Postgres"
  create_db
  wait_healthy "$DB" 90 || { echo "Postgres did not become healthy" >&2; save_logs "$DB"; exit 1; }
fi

# --- Caddy settings ---------------------------------------------------------
# Prepared and checked before the app is stopped, so that a mistake in them
# changes nothing.
#
# TLS_MODE: a bare IP gets a certificate from Caddy's internal CA; a domain
# gets a Cloudflare Origin CA certificate when one is given, else one from
# Let's Encrypt (ACME).
if [[ $SITE_ADDRESS =~ ^[0-9.]+$ || $SITE_ADDRESS == *:* ]]; then
  TLS_MODE=internal
  [[ $CLOUDFLARE == true ]] && echo "warning: CLOUDFLARE=true with a bare IP; Cloudflare proxies only DNS names" >&2
elif [[ -n "${CF_ORIGIN_CERT:-}" ]]; then
  TLS_MODE=origin
else
  TLS_MODE=acme
fi

# Cloudflare's published IP ranges (https://www.cloudflare.com/ips/), with
# the list as of this script as a fallback if they cannot be fetched.
CF_RANGES_FALLBACK="173.245.48.0/20 103.21.244.0/22 103.22.200.0/22 103.31.4.0/22
141.101.64.0/18 108.162.192.0/18 190.93.240.0/20 188.114.96.0/20 197.234.240.0/22
198.41.128.0/17 162.158.0.0/15 104.16.0.0/13 104.24.0.0/14 172.64.0.0/13
131.0.72.0/22 2400:cb00::/32 2606:4700::/32 2803:f800::/32 2405:b500::/32
2405:8100::/32 2a06:98c0::/29 2c0f:f248::/32"
cloudflare_ranges() {
  local v4 v6
  v4=$(curl -fsS --max-time 10 https://www.cloudflare.com/ips-v4 2>/dev/null) || v4=
  v6=$(curl -fsS --max-time 10 https://www.cloudflare.com/ips-v6 2>/dev/null) || v6=
  # Only accept a list that looks like CIDR ranges and nothing else.
  if [[ -n $v4 && -n $v6 ]] && ! grep -qvE '^([0-9.]+/[0-9]+|[0-9a-fA-F:]+/[0-9]+)?$' <<< "$v4"$'\n'"$v6"; then
    echo $v4 $v6
  else
    echo "warning: could not fetch Cloudflare IP ranges; using the built-in list" >&2
    echo $CF_RANGES_FALLBACK
  fi
}
if [[ $CLOUDFLARE == true ]]; then
  CF_RANGES=$(cloudflare_ranges)
  TRUSTED_PROXIES=$CF_RANGES
  # private_ranges: the smoke test below reaches Caddy through Docker's
  # port forwarding, from the bridge gateway.
  ALLOWED_REMOTES="$CF_RANGES private_ranges"
else
  TRUSTED_PROXIES=127.0.0.1/32 # nobody: no proxy in front of Caddy
  ALLOWED_REMOTES="0.0.0.0/0 ::/0"
fi

# Each configuration has a directory of its own, caddy/<conf>, with everything
# its container needs: image, env, Caddyfile and certs/. The name is a hash of
# the content (and of the log limit, so that changing that replaces the
# container too), so a directory never changes once it is complete. The link
# caddy/last-good points to the last one the site answered with.
CADDY_CONF=$(printf '%s|' "$CADDY_IMAGE" "$SITE_ADDRESS" "$TLS_MODE" "$TRUSTED_PROXIES" "$ALLOWED_REMOTES" \
  "$CADDYFILE" "${CF_ORIGIN_CERT:-}" "${CF_ORIGIN_KEY:-}" "${LOG_OPTS[*]}" | sha256sum | cut -c1-16)
CURRENT_CONF=$(docker inspect -f '{{index .Config.Labels "conf"}}' "$CADDY" 2>/dev/null || true)

# "image" is written last: a directory without it is incomplete.
save_caddy_conf() { # conf, image, env, Caddyfile, certificate, key
  [[ ! -s caddy/$1/image ]] || return 0
  ( umask 077
    mkdir -p "caddy/$1/certs"
    printf '%s\n' "$3" > "caddy/$1/env"
    printf '%s\n' "$4" > "caddy/$1/Caddyfile"
    if [[ -n $5 ]]; then
      printf '%s\n' "$5" > "caddy/$1/certs/origin.pem"
      printf '%s\n' "$6" > "caddy/$1/certs/origin.key"
    fi
    printf '%s\n' "$2" > "caddy/$1/image" )
}

caddy_args() { # conf; sets CADDY_ARGS
  CADDY_ARGS=(--env-file "caddy/$1/env"
    -v "$PWD/caddy/$1/Caddyfile:/etc/caddy/Caddyfile:ro"
    -v "$PWD/caddy/$1/certs:/certs:ro")
}

# The first deploy with this script: save what the running Caddy uses, so that
# there is something to go back to. Read from inside the container, because the
# workflow has already replaced the file next to this script.
if [[ -n $CURRENT_CONF && ! -e caddy/last-good ]]; then
  if RUNNING=$(docker exec "$CADDY" cat /etc/caddy/Caddyfile 2>/dev/null); then
    save_caddy_conf "$CURRENT_CONF" "$(docker inspect -f '{{.Config.Image}}' "$CADDY")" \
      "$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$CADDY" | grep -E '^(SITE_ADDRESS|TLS_MODE|TRUSTED_PROXIES|ALLOWED_REMOTES)=')" \
      "$RUNNING" \
      "$(docker exec "$CADDY" cat /certs/origin.pem 2>/dev/null || true)" \
      "$(docker exec "$CADDY" cat /certs/origin.key 2>/dev/null || true)"
    ln -sfn "$CURRENT_CONF" caddy/last-good
  else
    echo "warning: could not read the running Caddy's configuration, so it is not saved: there is nothing to go back to if the new one fails" >&2
  fi
fi

if [[ $CADDY_CONF != "$CURRENT_CONF" ]]; then
  echo "==> Checking the new Caddy configuration"
  save_caddy_conf "$CADDY_CONF" "$CADDY_IMAGE" \
    "$(printf '%s\n' "SITE_ADDRESS=$SITE_ADDRESS" "TLS_MODE=$TLS_MODE" "TRUSTED_PROXIES=$TRUSTED_PROXIES" "ALLOWED_REMOTES=$ALLOWED_REMOTES")" \
    "$CADDYFILE" "${CF_ORIGIN_CERT:-}" "${CF_ORIGIN_KEY:-}"
  caddy_args "$CADDY_CONF"
  if ! CHECK=$(docker run --rm --network none "${CADDY_ARGS[@]}" "$CADDY_IMAGE" caddy validate --config /etc/caddy/Caddyfile 2>&1); then
    printf '%s\n' "$CHECK" | tail -n 5 >&2
    echo "The Caddy configuration is not valid; nothing was changed" >&2
    exit 1
  fi
fi

# --- App --------------------------------------------------------------------
run_app() {
  docker run -d --name "$APP" --network "$NET" --restart unless-stopped "${LOG_OPTS[@]}" \
    -e EXPENSE_DATABASE_URL="postgres://expense:${POSTGRES_PASSWORD}@${DB}:5432/expense?sslmode=disable" \
    -e EXPENSE_TRUSTED_PROXIES="$NET_SUBNETS" \
    "$1" >/dev/null
}

# The published tag of an image, to name a dump after the image that was
# running with that database: the sha- tag the container was started with or
# that the image still has, else the one its commit would have. An image pulled
# as "tag@sha256:..." has no tag of its own.
image_tag() { # image, reference the container was started with
  local ref rev
  ref=$(docker image inspect -f '{{range .RepoTags}}{{println .}}{{end}}' "$1" 2>/dev/null) || ref=
  ref=$(grep -m1 -E ':sha-[^:]*$' <<< "${2%%@*}"$'\n'"$ref") || ref=
  if [[ -z $ref ]]; then
    rev=$(docker image inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$1" 2>/dev/null) || rev=
    if [[ $rev =~ ^[0-9a-f]{40}$ ]]; then ref=:sha-${rev:0:7}; else ref=:unknown; fi
  fi
  ref=${ref##*:}
  echo "${ref//[^A-Za-z0-9._-]/_}"
}

# Dumps the database to $BACKUP. Written under another name first, so that
# only complete dumps look like one.
BACKUP=
backup_db() { # schema version, image tag
  local file err
  file=backups/expense-$(date -u +%Y%m%dT%H%M%SZ)-v$1-$2.dump
  install -d -m 700 backups || return 1
  rm -f backups/*.partial
  err=$(private_file pg_dump) || return 1
  if ! ( umask 077; docker exec "$DB" pg_dump -U expense -d expense -Fc > "$file.partial" 2> "$err" ) || ! mv "$file.partial" "$file"; then
    rm -f "$file.partial"
    echo "    Errors (on the instance): $PWD/$err" >&2
    return 1
  fi
  rm -f "$err"
  BACKUP=$file
}

# Puts $BACKUP back as the database "expense". It is restored next to the
# current one, which is then renamed and kept: it holds whatever was written
# after the dump, and if the restore fails nothing has changed. Connections to
# the current one are turned off meanwhile: a database in use cannot be renamed.
restore_db() {
  local stamp err
  stamp=$(date -u +%Y%m%d%H%M%S)
  # pg_restore's errors quote the rows they failed on.
  err=$(private_file pg_restore) || return 1
  psql_db postgres -c "CREATE DATABASE expense_restore_$stamp" || return 1
  if ! docker exec -i "$DB" pg_restore -U expense -d "expense_restore_$stamp" --exit-on-error < "$BACKUP" > "$err" 2>&1 ||
    ! psql_db postgres -c "ALTER DATABASE expense WITH ALLOW_CONNECTIONS false" ||
    ! psql_db postgres -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = 'expense'" >/dev/null ||
    ! psql_db postgres --single-transaction \
      -c "ALTER DATABASE expense RENAME TO expense_failed_$stamp" \
      -c "ALTER DATABASE expense_failed_$stamp WITH ALLOW_CONNECTIONS true" \
      -c "ALTER DATABASE expense_restore_$stamp RENAME TO expense"; then
    psql_db postgres -c "ALTER DATABASE expense WITH ALLOW_CONNECTIONS true" || true
    psql_db postgres -c "DROP DATABASE IF EXISTS expense_restore_$stamp" || true
    echo "    Errors (on the instance): $PWD/$err" >&2
    return 1
  fi
  rm -f "$err"
  echo "The database of the failed deploy is kept as expense_failed_$stamp" >&2
}

# Starts the last healthy image again after a failed or interrupted deploy.
roll_back() {
  local now=
  # Only the new container's logs: before that it is still the old one.
  if [[ $NEW_APP == true ]]; then
    save_app_logs
  fi
  docker rm -f "$APP" >/dev/null 2>&1 || true
  # First of all, a database: the replacement may have been cut short.
  if [[ $DB_SWAP == true ]]; then
    DB_SWAP=false
    if ! swap_db_back; then
      echo "The database did not start; the app is stopped (docs/deploy.md)" >&2
      return
    fi
  fi
  if [[ -z "$PREVIOUS" ]]; then
    echo "There is no earlier image to roll back to; the app is stopped" >&2
    return
  fi
  # Without a migration the previous image can use the database as it is,
  # with anything written since the dump.
  for _ in 1 2 3 4 5; do # a failed read may be momentary
    now=$(schema_version) && break
    now=
    sleep 2
  done
  if [[ -n "$VERSION" && -z "$now" ]]; then
    echo "Cannot read the schema version, so the backup is not restored. If the previous image does not start, restore ${BACKUP:+$PWD/$BACKUP }by hand (docs/deploy.md)" >&2
    now=$VERSION
  fi
  if [[ -n "$BACKUP" && "$now" != "$VERSION" ]]; then
    echo "==> The database was migrated from version $VERSION to $now; restoring $BACKUP" >&2
    if ! restore_db; then
      echo "Could not restore the backup; the app is stopped. Restore $PWD/$BACKUP by hand (docs/deploy.md)" >&2
      return
    fi
  fi
  echo "==> Rolling back to the last healthy image (commit $PREVIOUS)" >&2
  if run_app "$LAST_GOOD" && wait_healthy "$APP" 120; then
    echo "==> Rolled back" >&2
  else
    echo "Rollback is not healthy either" >&2
    save_app_logs
  fi
}

# From the moment the app is stopped until the new one is healthy, every way
# out of this script goes through roll_back: a failed command, a signal, or
# output nobody reads any more. Signals are ignored while it runs, so that a
# second one cannot stop it half way.
APP_DOWN=false
NEW_APP=false # the new container has been started
DB_SWAP=false # the database container is being replaced
CADDY_CHANGED=false # from replacing Caddy until the site answers through it
on_exit() {
  local status=$?
  trap '' HUP INT TERM PIPE
  if [[ $APP_DOWN == true ]]; then
    set +e
    APP_DOWN=false
    echo "==> The deploy did not finish" >&2
    roll_back
    (( status != 0 )) || status=1
  elif [[ $CADDY_CHANGED == true ]]; then
    set +e
    CADDY_CHANGED=false
    roll_back_caddy
    (( status != 0 )) || status=1
  fi
  exit "$status"
}
trap on_exit EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 141' PIPE
trap 'exit 143' TERM

# Commit of the last healthy image; empty when there is none.
PREVIOUS=
if docker image inspect "$LAST_GOOD" >/dev/null 2>&1; then
  PREVIOUS=$(docker image inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$LAST_GOOD")
  PREVIOUS=${PREVIOUS:-unknown}
fi
echo "==> Deploying $IMAGE${PREVIOUS:+ (last healthy: commit $PREVIOUS)}"
VERSION=$(schema_version) || { echo "Cannot read the database's schema version; nothing was changed" >&2; exit 1; }
# The image the database belongs to; the app container is gone after an
# interrupted deploy.
RUNNING_IMAGE=$(docker inspect -f '{{.Image}}' "$APP" 2>/dev/null) || RUNNING_IMAGE=$LAST_GOOD
RUNNING_REF=$(docker inspect -f '{{.Config.Image}}' "$APP" 2>/dev/null) || RUNNING_REF=
RUNNING_TAG=$(image_tag "$RUNNING_IMAGE" "$RUNNING_REF")
APP_DOWN=true
# Stopped before the dump, so that no write can fall between the two. "stop"
# lets the server finish the requests it is handling (it takes up to 5 seconds).
docker stop -t 15 "$APP" >/dev/null 2>&1 || true
docker rm -f "$APP" >/dev/null 2>&1 || true
if [[ -n "$VERSION" ]]; then
  echo "==> Backing up the database (schema version $VERSION)"
  if ! backup_db "$VERSION" "$RUNNING_TAG"; then
    echo "Could not back up the database; not deploying" >&2
    exit 1
  fi
  echo "    $PWD/$BACKUP"
fi

# Replaces the database container, on the same data. Only now: the app is
# stopped and the dump is made. The old container is set aside, not removed,
# until the new one answers with the same schema.
swap_db() {
  local now
  DB_SWAP=true
  docker stop -t 120 "$DB" >/dev/null || return 1
  docker rename "$DB" "$DB_OLD" || return 1
  create_db && wait_healthy "$DB" 90 && now=$(schema_version) && [[ $now == "$VERSION" ]] || return 1
  # One step from "go back to it" to "done with it", wherever this is stopped.
  docker rename "$DB_OLD" "$DB_REPLACED" || return 1
  DB_SWAP=false
  docker rm "$DB_REPLACED" >/dev/null || echo "warning: could not remove $DB_REPLACED; the next deploy tries again" >&2
}
if [[ $RECREATE_DB == true ]]; then
  echo "==> Recreating the database container with $PG_IMAGE and a log limit (the data stays)"
  swap_db || { echo "The new database container does not work" >&2; exit 1; }
fi

NEW_APP=true
if ! run_app "$IMAGE" || ! wait_healthy "$APP" 120; then
  echo "New app container is not healthy" >&2
  exit 1
fi
# Already here, not after the HTTPS check below: if that fails, this app keeps
# running, and it may have migrated the database. Before APP_DOWN=false, so
# that a new app that keeps running is always the marked one.
NEW_IMAGE=$(docker inspect -f '{{.Image}}' "$APP")
OLD_IMAGE=$(docker image inspect -f '{{.Id}}' "$LAST_GOOD" 2>/dev/null) || OLD_IMAGE=
# Not when the same image is deployed again: "previous" stays the one before.
if [[ -n $OLD_IMAGE && $OLD_IMAGE != "$(docker image inspect -f '{{.Id}}' "$NEW_IMAGE")" ]]; then
  docker tag "$OLD_IMAGE" "$PREVIOUS_GOOD"
fi
docker tag "$NEW_IMAGE" "$LAST_GOOD"
APP_DOWN=false
# Newest first by name, which starts with the time.
if [[ -d backups ]]; then
  find backups -maxdepth 1 -name 'expense-*.dump' | sort -r |
    awk -v keep="$KEEP_BACKUPS" -v max="$MAX_BACKUPS" \
      -v cutoff="backups/expense-$(date -u -d "$KEEP_BACKUP_DAYS days ago" +%Y%m%dT%H%M%SZ)" \
      'NR > max || (NR > keep && $0 < cutoff)' | xargs -r rm -f
fi
# Oldest first by name; keep the last ones.
if [[ -d logs ]]; then
  find logs -maxdepth 1 -name 'deploy-*.log' | sort | head -n "-$KEEP_LOGS" | xargs -r rm -f
fi

# --- Caddy (HTTPS on 443) ---------------------------------------------------
# Recreated only when its configuration changes (Caddy version, Caddyfile, site
# address, TLS mode, Cloudflare ranges, origin certificate, log limit), so certificates
# (kept in the caddy-data volume) and open connections survive app deploys.
start_caddy() { # conf
  caddy_args "$1"
  docker rm -f "$CADDY" >/dev/null 2>&1 || true
  docker run -d --name "$CADDY" --network "$NET" --restart unless-stopped \
    --label "conf=$1" \
    -p 80:80 -p 443:443 -p 443:443/udp \
    "${LOG_OPTS[@]}" "${CADDY_ARGS[@]}" \
    -v expensetrackr-caddy-data:/data \
    -v expensetrackr-caddy-config:/config \
    "$(<"caddy/$1/image")" >/dev/null
}

# Asks for the site through Caddy.
# -k: with a bare IP Caddy serves a certificate from its own internal CA, and
# a Cloudflare Origin CA certificate is trusted only by Cloudflare.
ask_site() { # address, curl arguments...
  local address=$1; shift
  curl -sSk --max-time 10 --resolve "${address}:443:127.0.0.1" "https://${address}/api/healthz" -o /dev/null "$@"
}

wait_site() { # address, seconds
  local deadline=$((SECONDS + $2)) restarts
  while (( SECONDS < deadline )); do
    ask_site "$1" -f >/dev/null 2>&1 && return 0
    # No use waiting for a Caddy that keeps exiting.
    restarts=$(docker inspect -f '{{.RestartCount}}' "$CADDY" 2>/dev/null) || return 1
    (( restarts < 4 )) || return 1
    sleep 2
  done
  return 1
}

# Starts the last working Caddy again (called by on_exit).
roll_back_caddy() {
  local conf address
  if ! conf=$(readlink caddy/last-good) || [[ $conf == "$CADDY_CONF" ]]; then
    echo "There is no earlier Caddy configuration to go back to" >&2
    return
  fi
  echo "==> Going back to the last working Caddy configuration" >&2
  address=$(sed -n 's/^SITE_ADDRESS=//p' "caddy/$conf/env")
  if start_caddy "$conf" && wait_site "$address" 60; then
    echo "==> https://$address answers again; the new app keeps running" >&2
  else
    echo "https://$address does not answer with it either" >&2
    save_logs "$CADDY"
  fi
}

if [[ $CADDY_CONF != "$CURRENT_CONF" ]]; then
  echo "==> (Re)starting Caddy for $SITE_ADDRESS (tls: $TLS_MODE, cloudflare: $CLOUDFLARE)"
  CADDY_CHANGED=true
  start_caddy "$CADDY_CONF"
else
  docker start "$CADDY" >/dev/null
fi

# --- Smoke test through HTTPS -----------------------------------------------
# Up to 3 minutes: with a domain, the first Let's Encrypt certificate is
# obtained while we wait.
if ! wait_site "$SITE_ADDRESS" 180; then
  echo "App is healthy but https://${SITE_ADDRESS}/api/healthz does not answer through Caddy:" >&2
  ask_site "$SITE_ADDRESS" -v 2>&1 | grep -E '^\*|^< HTTP|curl:' >&2 || true
  # Caddy's own start-up errors; its other lines name visitors.
  save_logs "$CADDY"
  [[ -z $SAVED ]] || grep -E '^Error: ' "$SAVED" | tail -n 3 >&2 || true
  exit 1
fi
ln -sfn "$CADDY_CONF" caddy/last-good
CADDY_CHANGED=false
echo "==> Healthy at https://${SITE_ADDRESS}"
# The nightly backup, independent of deploys (backup.sh, docs/backups.md). A
# problem with it is reported, but does not fail a deploy that is already live.
if [[ -x backup.sh ]]; then
  ./backup.sh install || echo "warning: could not install the nightly backup timer" >&2
  ./backup.sh check || true
fi
# Where earlier versions of this script kept the origin certificate.
rm -f certs/origin.pem certs/origin.key

# Removes the app's older images: every deploy pulls a new one, on the same disk
# as the database. Only references of the app's own repository, never forced.
# An image pulled as "tag@sha256:..." is listed without a tag, so it is removed
# by its digest.
remove_old_images() {
  local repo=${IMAGE%%@*} keep id name tag digest ref
  [[ ${repo##*/} != *:* ]] || repo=${repo%:*}
  keep=$(docker image inspect -f '{{.Id}}' "$LAST_GOOD" "$PREVIOUS_GOOD" 2>/dev/null) || true
  [[ -n $keep ]] || return 0
  while read -r id name tag digest; do
    [[ -n $id ]] || continue
    if [[ $tag != '<none>' ]]; then ref=$name:$tag
    elif [[ $digest != '<none>' ]]; then ref=$name@$digest
    else continue # pruned below
    fi
    grep -qxF "$id" <<< "$keep" || docker image rm "$ref" < /dev/null > /dev/null 2>&1 ||
      echo "warning: could not remove the old image $ref" >&2
  done <<< "$(docker image ls --no-trunc --digests --format '{{.ID}} {{.Repository}} {{.Tag}} {{.Digest}}' "$repo")"
}
remove_old_images || echo "warning: could not remove old images" >&2
docker image prune -f >/dev/null || echo "warning: could not prune images" >&2
