#!/usr/bin/env bash
# Runs the real deploy.sh on this machine's Docker, with stub app images from
# a local registry and stand-ins for sudo and systemctl (issue #437):
#
#   deploy-test.sh                 every scenario
#   deploy-test.sh NAME...         only these (deploy-test.sh --list)
#
# It checks what a deploy leaves behind (which app runs, whether the data is
# there, the exit status, whether the site answers), not what the script
# prints.
#
# deploy.sh uses fixed names and ports 80 and 443, so the test refuses to run
# if anything called expensetrackr already exists here: it could be real data.
#
# DEPLOY_SH tests another copy of the script (e.g. to see the test fail).
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
SRC=$(dirname "$HERE")
DEPLOY_SH=${DEPLOY_SH:-$SRC/deploy.sh}
REGISTRY=etr-deploy-test-registry
REGISTRY_IMAGE=registry:2@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373
LAST_GOOD=expensetrackr:last-good
PREVIOUS_GOOD=expensetrackr:previous
SAVED=etr-deploy-test-saved
STUB=etr-deploy-test-stub
SCENARIOS=(first-install normal-deploy unhealthy unhealthy-migrated failed-backup
  latest two-deploys output-closed client-killed terminated
  bad-caddyfile broken-caddyfile caddy-unchanged
  old-images postgres-update postgres-broken postgres-major
  postgres-interrupted postgres-leftover)

if [[ ${1:-} == --list ]]; then
  printf '%s\n' "${SCENARIOS[@]}"
  exit 0
fi
(($#)) || set -- "${SCENARIOS[@]}"
for s in "$@"; do
  [[ " ${SCENARIOS[*]} " == *" $s "* ]] || { echo "Unknown scenario $s (see --list)" >&2; exit 2; }
done

die() { echo "FAIL setup: $*" >&2; exit 1; }
ours() { # what deploy.sh creates
  docker ps -a --format '{{.Names}}' | grep '^expensetrackr-' || true
  docker volume ls --format '{{.Name}}' | grep '^expensetrackr-' || true
  docker network ls --format '{{.Name}}' | grep -x expensetrackr || true
}

# --- Refuse, before anything is created --------------------------------------
docker info >/dev/null 2>&1 || die "Docker is not running"
found=$(ours)
[[ -z $found ]] || die "these already exist and may hold real data, so nothing was run:"$'\n'"$found"
docker container inspect "$REGISTRY" >/dev/null 2>&1 && die "container $REGISTRY already exists (another run?)"
found=$(docker images --format '{{.Repository}}:{{.Tag}}' "$SAVED")
[[ -z $found ]] || die "left from a run that was killed; tag as expensetrackr:<tag> again, or remove:"$'\n'"$found"
for port in 80 443; do
  if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then die "port $port is in use"; fi
done

# --- The throwaway directory -------------------------------------------------
# Left behind for a look; it holds only test data.
SB=$(mktemp -d "${TMPDIR:-/tmp}/expensetrackr-deploy-test.XXXXXX")
mkdir "$SB/shim" "$SB/app" "$SB/out" "$SB/units"
# Everything next to deploy.sh, as the instance would have it.
find "$SRC" -maxdepth 1 -type f -exec cp {} "$SB/app/" \;
cp "$DEPLOY_SH" "$SB/app/deploy.sh"
chmod +x "$SB/app/deploy.sh"
cp "$SB/app/Caddyfile" "$SB/Caddyfile.orig"

# Changes the copy; if deploy.sh words it differently, stop here rather than
# run for an hour or test nothing.
adapt() { # text to find, replacement
  grep -qF -- "$1" "$SB/app/deploy.sh" || die "deploy.sh no longer contains '$1'; update the adapt lines in deploy-test.sh"
  local script
  script=$(<"$SB/app/deploy.sh")
  printf '%s\n' "${script//"$1"/"$2"}" >"$SB/app/deploy.sh"
}
# The waits are minutes long.
adapt 'wait_healthy "$APP" 120' 'wait_healthy "$APP" 10'
adapt 'wait_site "$SITE_ADDRESS" 180' 'wait_site "$SITE_ADDRESS" 10'
adapt 'wait_site "$address" 60' 'wait_site "$address" 20'
adapt 'create_db && wait_healthy "$DB" 90' 'create_db && wait_healthy "$DB" 15'
# Only on 127.0.0.1, where site() asks. Some GitHub runners have a proxy of
# their own on 127.0.0.2:443, and then Docker cannot publish 443 on every address
# (https://github.com/actions/runner-images/issues/15496).
adapt '-p 80:80 -p 443:443 -p 443:443/udp' '-p 127.0.0.1:80:80 -p 127.0.0.1:443:443 -p 127.0.0.1:443:443/udp'
cp "$SB/app/deploy.sh" "$SB/deploy.sh.short"

# sudo runs the command as this user. Paths in /etc (systemd units) are moved
# into the sandbox, "docker ... prune" is not run outside CI, and pg_dump fails
# while the file fail-pg_dump exists.
cat >"$SB/shim/sudo" <<SHIM
#!/usr/bin/env bash
if [[ \$1 == docker ]]; then
  if [[ \${CI:-} != true && " \$* " == *" prune "* ]]; then exit 0; fi
  if [[ -e "$SB/fail-pg_dump" && "\$*" == *pg_dump* ]]; then
    touch "$SB/pg_dump-failed"
    echo "pg_dump: simulated failure" >&2
    exit 1
  fi
  exec "\$@"
fi
args=()
for a in "\$@"; do
  if [[ \$a == /etc/* ]]; then a="$SB\$a"; mkdir -p "\${a%/*}"; fi
  args+=("\$a")
done
exec "\${args[@]}"
SHIM
printf '#!/bin/sh\nexit 0\n' >"$SB/shim/systemctl"
chmod +x "$SB/shim/sudo" "$SB/shim/systemctl"
export PATH="$SB/shim:$PATH" SITE_ADDRESS=127.0.0.1
# Where backup.sh, run by deploy.sh, installs its systemd units.
export UNIT_DIR=$SB/units
unset CLOUDFLARE CF_ORIGIN_CERT CF_ORIGIN_KEY GHCR_TOKEN
# Nor any backup settings from this shell.
unset BACKUP_BUCKET BACKUP_REGION BACKUP_RECIPIENT_CERT BACKUP_ACCESS_KEY_ID BACKUP_SECRET_ACCESS_KEY

# --- Cleanup: only what this run created --------------------------------------
# Images of an earlier deploy on this machine are set aside under names of our
# own (a tag can be an image's only reference) and named back at the end.
set_aside() { # image, tag of $SAVED
  docker image inspect "$1" >/dev/null 2>&1 || return 0
  docker tag "$1" "$SAVED:$2"
  docker rmi "$1" >/dev/null
}
put_back() { # image, tag of $SAVED
  docker image inspect "$SAVED:$2" >/dev/null 2>&1 || return 0
  if ! docker tag "$SAVED:$2" "$1"; then
    echo "warning: could not restore $1; it is $SAVED:$2" >&2
  elif ! docker rmi "$SAVED:$2" >/dev/null; then
    echo "warning: could not remove the tag $SAVED:$2" >&2
  fi
}
RUNNING=
R=
remove_install() {
  local name
  for name in expensetrackr-app expensetrackr-db expensetrackr-caddy \
    expensetrackr-db-previous expensetrackr-db-replaced; do
    docker rm -f -v "$name" >/dev/null 2>&1 || true
  done
  for name in expensetrackr-pgdata expensetrackr-caddy-data expensetrackr-caddy-config; do
    docker volume rm "$name" >/dev/null 2>&1 || true
  done
  docker network rm expensetrackr >/dev/null 2>&1 || true
  docker rmi "$LAST_GOOD" "$PREVIOUS_GOOD" >/dev/null 2>&1 || true
}
# Every reference to a repository of the test registry, by tag or by digest.
remove_images() { # repository
  docker images --digests --format '{{.Repository}} {{.Tag}} {{.Digest}}' "$1" |
    while read -r name tag digest; do
      if [[ $tag != '<none>' ]]; then echo "$name:$tag"; else echo "$name@$digest"; fi
    done | xargs -r docker rmi >/dev/null 2>&1 || true
}
cleanup() {
  trap '' INT TERM HUP
  if [[ -n $RUNNING ]]; then
    echo "FAIL $RUNNING: a command of the test itself failed, or it was stopped"
    [[ ! -f ${OUT:-} ]] || tail -n 30 "$OUT"
    echo "Deploy output and files: $SB"
  fi
  # A deploy that is still running must end before its containers are removed.
  local p
  for p in /proc/[0-9]*; do
    [[ $(readlink "$p/cwd" 2>/dev/null) != "$SB/app" || ${p#/proc/} == "$$" ]] || kill -KILL "${p#/proc/}" 2>/dev/null || true
  done
  remove_install
  docker rm -f -v "$REGISTRY" >/dev/null 2>&1 || true
  if [[ -n $R ]]; then
    remove_images "$R"
    remove_images "${R%/app}/pg"
  fi
  docker images --format '{{.Repository}}:{{.Tag}}' "$STUB" | xargs -r docker rmi >/dev/null 2>&1 || true
  put_back "$LAST_GOOD" last-good
  put_back "$PREVIOUS_GOOD" previous
}
trap cleanup EXIT
trap 'exit 130' INT TERM HUP
set_aside "$LAST_GOOD" last-good
set_aside "$PREVIOUS_GOOD" previous

# --- Registry and stub images -------------------------------------------------
PG_IMAGE=$(sed -n 's/^PG_IMAGE=//p' "$SB/app/deploy.sh")
[[ -n $PG_IMAGE ]] || die "no PG_IMAGE= line in deploy.sh"
docker run -d --name "$REGISTRY" -p 127.0.0.1::5000 "$REGISTRY_IMAGE" >/dev/null
R=$(docker port "$REGISTRY" 5000/tcp | head -n 1)/app

build() { # tag, build arguments...
  local tag=$1; shift
  docker build -q -f "$HERE/stub/variant.Dockerfile" --build-arg BASE="$STUB:base" "$@" \
    -t "$R:$tag" "$HERE/stub" >/dev/null || die "cannot build the stub image $tag"
  docker push -q "$R:$tag" >/dev/null || die "cannot push the stub image $tag"
}
docker build -q --build-arg PG_IMAGE="$PG_IMAGE" \
  -t "$STUB:base" "$HERE/stub" >/dev/null || die "cannot build the stub base image"
build v1 --build-arg N=1
build v2 --build-arg N=2
# The workflow names the image by tag and digest: repo:sha-abc1234@sha256:...
V2_DIGEST=$(docker image inspect -f '{{range .RepoDigests}}{{println .}}{{end}}' "$R:v2" | sed -n "s|^$R@||p")
[[ $V2_DIGEST == sha256:* ]] || die "no digest for the stub image v2"
build slow --build-arg N=3 --build-arg SLOW=5
build bad --build-arg N=8 --build-arg BAD=1
build badmig --build-arg N=9 --build-arg BAD=1 --build-arg SCHEMA=16

# Other Postgres images of the same PG_IMAGE: one that works, one that never
# starts, and one that says it is the next major version.
PG=${R%/app}/pg
MAJOR=$(docker run --rm --network none --entrypoint postgres "$PG_IMAGE" --version | sed -n 's/^postgres (PostgreSQL) \([0-9]*\).*/\1/p')
[[ -n $MAJOR ]] || die "cannot tell the version of $PG_IMAGE"
pg_build() { # tag, Dockerfile lines after FROM
  printf 'FROM %s\n%b\n' "$PG_IMAGE" "$2" | docker build -q -t "$PG:$1" - >/dev/null || die "cannot build the Postgres stub $1"
  docker push -q "$PG:$1" >/dev/null || die "cannot push the Postgres stub $1"
}
pg_build update 'LABEL test=update'
pg_build broken 'STOPSIGNAL SIGKILL\nENTRYPOINT ["sleep", "9999"]'
pg_build major "RUN printf '#!/bin/sh\\\\necho \"postgres (PostgreSQL) $((MAJOR + 1)).0\"\\\\n' > /usr/local/bin/postgres"

# --- Helpers ------------------------------------------------------------------
cd "$SB/app"
RUNS=0
OUT=
new_out() { RUNS=$((RUNS + 1)); OUT=$SB/out/$NAME-$RUNS.log; }
deploy() { # tag; sets RC
  new_out
  RC=0
  IMAGE=$R:$1 timeout 150 ./deploy.sh >"$OUT" 2>&1 </dev/null || RC=$?
}
sql() { docker exec expensetrackr-db psql -U expense -d expense -qtAX -v ON_ERROR_STOP=1 -c "$1"; }
app_n() { docker exec expensetrackr-app printenv N 2>/dev/null || echo none; }
app_health() { docker inspect -f '{{.State.Health.Status}}' expensetrackr-app 2>/dev/null || echo none; }
site() { curl -sk --noproxy '*' --max-time 5 https://127.0.0.1/ 2>/dev/null || echo "no answer"; }
ids() { docker inspect -f '{{.Id}} {{.State.StartedAt}}' "$@"; }
runs_image() { [[ $(docker inspect -f '{{.Config.Image}}' expensetrackr-app 2>/dev/null) == "$R:$1" ]]; }
back_to_v1() { [[ $(app_n) == 1 && $(app_health) == healthy && $(site) == ok1 ]]; }
gone() { ! kill -0 "$1" 2>/dev/null; }
wait_for() { # seconds, command...
  local deadline=$((SECONDS + $1)); shift
  until "$@"; do
    ((SECONDS < deadline)) || return 1
    sleep 0.2
  done
}
caddyfile() { # sed expression, which must change something
  sed "$1" "$SB/Caddyfile.orig" >Caddyfile.next
  ! cmp -s Caddyfile.next "$SB/Caddyfile.orig" || die "Caddyfile no longer matches '$1'"
  mv -f Caddyfile.next Caddyfile
}

WHY=
failed() { WHY+="${WHY:+; }$*"; }
expect() { # what, expected, actual
  [[ $2 == "$3" ]] || failed "$1 is '$3', expected '$2'"
}
expect_ok() { expect "exit status" 0 "$RC"; }
expect_failure() { [[ $RC != 0 ]] || failed "the deploy succeeded, expected it to fail"; }
expect_running() { # N
  expect "running app" "$1" "$(app_n)"
  expect "app health" healthy "$(app_health)"
  expect "site" "ok$1" "$(site)"
}
expect_data() {
  expect "data" kept "$(sql "SELECT x FROM data WHERE x = 'kept'" 2>&1)"
}

# The state every scenario starts from: installed, v1 healthy, one row of data.
# After a failed scenario, installed again from nothing.
DIRTY=false
baseline() {
  if [[ $DIRTY == true ]]; then
    remove_install
    rm -f .env caddy/last-good
    DIRTY=false
  fi
  cp "$SB/Caddyfile.orig" Caddyfile
  cp "$SB/deploy.sh.short" deploy.sh
  if ! back_to_v1; then
    deploy v1
    { [[ $RC == 0 ]] && back_to_v1; } || { failed "setup: cannot deploy v1 (exit $RC)"; return 1; }
  fi
  sql "DELETE FROM data; INSERT INTO data VALUES ('kept')" >/dev/null
}

# --- Scenarios ----------------------------------------------------------------
first_install() {
  remove_install
  rm -f .env caddy/last-good
  deploy v1
  expect_ok
  expect_running 1
  expect "schema" 15 "$(sql 'SELECT max(version) FROM schema_migrations' 2>&1)"
}

normal_deploy() {
  baseline || return 0
  deploy "v2@$V2_DIGEST"
  expect_ok
  expect_running 2
  expect_data
  [[ -n $(find . -name '*.dump' -size +0) ]] || failed "no database dump was written"
  [[ ! -f backup.sh || -n $(ls ../units) ]] || failed "backup.sh is there but no timer was installed"
}

unhealthy() {
  baseline || return 0
  deploy bad
  expect_failure
  expect_running 1
  expect_data
}

unhealthy_migrated() {
  baseline || return 0
  deploy badmig
  expect_failure
  expect_running 1
  expect_data
  expect "schema" 15 "$(sql 'SELECT max(version) FROM schema_migrations' 2>&1)"
}

failed_backup() {
  baseline || return 0
  rm -f ../pg_dump-failed
  touch ../fail-pg_dump
  deploy v2
  rm -f ../fail-pg_dump
  [[ -e ../pg_dump-failed ]] || failed "the simulated pg_dump failure was never reached"
  expect_failure
  expect_running 1
  expect_data
}

publish_latest() { # tag; only in the registry, as after a publish
  docker pull -q "$R:$1" >/dev/null # deploy.sh may have removed old images
  docker tag "$R:$1" "$R:latest"
  docker push -q "$R:latest" >/dev/null
  docker rmi "$R:latest" >/dev/null
}
# "latest" has moved to the broken image by the time of the rollback.
latest() {
  baseline || return 0
  publish_latest v2
  deploy latest
  expect_ok
  expect_running 2
  publish_latest bad
  deploy latest
  expect_failure
  expect_running 2
  expect_data
}

two_deploys() {
  baseline || return 0
  local first rc1=0
  IMAGE=$R:slow timeout 150 ./deploy.sh >"$SB/out/$NAME-first.log" 2>&1 </dev/null &
  first=$!
  wait_for 30 runs_image slow || failed "the first deploy never started its app"
  deploy v2
  wait "$first" || rc1=$?
  expect "first deploy's exit status" 0 "$rc1"
  expect_ok
  expect_running 2
  expect_data
}

# Nobody reads the output any more while the app is down.
output_closed() {
  baseline || return 0
  local reader pid
  new_out
  mkfifo "$OUT.pipe"
  cat "$OUT.pipe" >"$OUT" &
  reader=$!
  IMAGE=$R:bad ./deploy.sh >"$OUT.pipe" 2>&1 </dev/null &
  pid=$!
  wait_for 30 runs_image bad || failed "the new app never started"
  kill "$reader"
  wait "$reader" 2>/dev/null || true
  wait_for 60 gone "$pid" || failed "the deploy did not end"
  RC=0
  wait "$pid" || RC=$?
  expect_failure
  expect_running 1
  expect_data
}

# The SSH connection drops: the --detach client and its session are killed.
client_killed() {
  baseline || return 0
  local client
  new_out
  IMAGE=$R:bad setsid ./deploy.sh --detach >"$OUT" 2>&1 </dev/null &
  client=$!
  wait_for 30 runs_image bad || failed "the new app never started"
  kill -HUP -- "-$client" 2>/dev/null || failed "the client had already ended"
  sleep 1
  kill -KILL -- "-$client" 2>/dev/null || true
  wait "$client" 2>/dev/null || true
  # Nobody is left to ask: the deploy has to finish its rollback by itself.
  wait_for 60 back_to_v1 || true
  expect_running 1
  expect_data
  # Let it end before the next scenario.
  flock -w 60 .deploy.lock true 2>/dev/null || true
}

terminated() {
  baseline || return 0
  local pid
  new_out
  IMAGE=$R:bad ./deploy.sh >"$OUT" 2>&1 </dev/null &
  pid=$!
  wait_for 30 runs_image bad || failed "the new app never started"
  kill -TERM "$pid" 2>/dev/null || failed "the deploy had already ended"
  RC=0
  wait "$pid" || RC=$?
  expect_failure
  expect_running 1
  expect_data
}

bad_caddyfile() {
  baseline || return 0
  local before
  before=$(ids expensetrackr-app expensetrackr-caddy)
  caddyfile 's/reverse_proxy/reverse_prxy/'
  deploy v2
  expect_failure
  expect "app and Caddy containers" "$before" "$(ids expensetrackr-app expensetrackr-caddy)"
  expect_running 1
}

# Valid, but points at a port nobody listens on.
broken_caddyfile() {
  baseline || return 0
  caddyfile 's/expensetrackr-app:8080/expensetrackr-app:9/'
  deploy v2
  expect_failure
  # The old configuration is back, and the new app keeps running behind it.
  expect_running 2
  expect_data
}

caddy_unchanged() {
  baseline || return 0
  local before
  before=$(ids expensetrackr-caddy)
  deploy v2
  expect_ok
  expect_running 2
  expect "Caddy container" "$before" "$(ids expensetrackr-caddy)"
}

has_image() { docker image inspect "$1" >/dev/null 2>&1; }

old_images() {
  baseline || return 0
  docker pull -q "$R:v1" >/dev/null
  deploy v2
  expect_ok
  has_image "$R:v1" || failed "the previous app image was removed"
  deploy slow
  expect_ok
  expect_running 3
  ! has_image "$R:v1" || failed "the image from two deploys ago is still there"
  has_image "$R:v2" || failed "the previous app image was removed"
  expect "previous image" N=2 "$(docker image inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$PREVIOUS_GOOD" | grep '^N=')"
}

# As a release that changes PG_IMAGE would.
use_postgres() { # tag
  sed "s|^PG_IMAGE=.*|PG_IMAGE=$PG:$1|" "$SB/deploy.sh.short" >deploy.sh
  grep -qxF "PG_IMAGE=$PG:$1" deploy.sh || die "no PG_IMAGE= line in deploy.sh"
}
db_image() { docker inspect -f '{{.Config.Image}}' expensetrackr-db 2>/dev/null || echo none; }
db_containers() { docker ps -a --filter name=expensetrackr-db --format '{{.Names}}' | sort | xargs; }

postgres_update() {
  baseline || return 0
  use_postgres update
  deploy v2
  expect_ok
  expect_running 2
  expect_data
  expect "database image" "$PG:update" "$(db_image)"
  expect "database containers" expensetrackr-db "$(db_containers)"
}

postgres_broken() {
  baseline || return 0
  local before
  before=$(db_image)
  use_postgres broken
  deploy v2
  expect_failure
  expect_running 1
  expect_data
  expect "database image" "$before" "$(db_image)"
  expect "database containers" expensetrackr-db "$(db_containers)"
}

postgres_major() {
  baseline || return 0
  local before
  before=$(ids expensetrackr-db expensetrackr-app)
  use_postgres major
  deploy v2
  expect_failure
  expect "database and app containers" "$before" "$(ids expensetrackr-db expensetrackr-app)"
  expect_running 1
  expect_data
}

# A deploy was killed between setting the old database container aside and
# seeing the new one work: the next deploy goes back to the old one first.
postgres_interrupted() {
  baseline || return 0
  docker stop -t 60 expensetrackr-db >/dev/null
  docker rename expensetrackr-db expensetrackr-db-previous
  docker run -d --name expensetrackr-db --entrypoint sleep "$PG_IMAGE" 9999 >/dev/null
  deploy v2
  expect_ok
  expect_running 2
  expect_data
  expect "database containers" expensetrackr-db "$(db_containers)"
}

# The container of an earlier replacement is in the way and cannot be removed
# (here because it runs): a new replacement stops before it changes anything,
# and a deploy that needs none goes on.
postgres_leftover() {
  baseline || return 0
  local before
  before=$(ids expensetrackr-db expensetrackr-app)
  docker run -d --name expensetrackr-db-replaced --entrypoint sleep "$PG_IMAGE" 9999 >/dev/null
  use_postgres update
  deploy v2
  expect_failure
  expect "database and app containers" "$before" "$(ids expensetrackr-db expensetrackr-app)"
  expect_running 1
  cp "$SB/deploy.sh.short" deploy.sh
  deploy v2
  expect_ok
  expect_running 2
  expect_data
  docker rm -f -v expensetrackr-db-replaced >/dev/null
}

# --- Run ----------------------------------------------------------------------
status=0
for NAME in "$@"; do
  WHY=
  OUT=
  start=$SECONDS
  RUNNING=$NAME
  "${NAME//-/_}"
  RUNNING=
  if [[ -z $WHY ]]; then
    echo "PASS $NAME ($((SECONDS - start))s)"
  else
    echo "FAIL $NAME ($((SECONDS - start))s): $WHY"
    if [[ -n $OUT && -f $OUT ]]; then
      echo "--- last output of deploy.sh"
      tail -n 30 "$OUT"
    fi
    DIRTY=true
    status=1
  fi
done
((status == 0)) || echo "Deploy output and files: $SB"
exit "$status"
