#!/usr/bin/env bash
# Nightly backup of the database, independent of deploys. Lives next to
# deploy.sh in ~/expensetrackr on the instance and runs as the deploy user.
#
#   ./backup.sh           dump now, and copy it off the instance if a bucket
#                         is configured (what the systemd timer runs)
#   ./backup.sh install   save the settings below and install or update the
#                         systemd timer (deploy.sh does this)
#   ./backup.sh check     warn if the last dump or copy is older than 2 days
#
# Dumps are backups/nightly-<UTC time>-v<schema version>.dump. Kept: the newest
# of each of the last 7 days that have one, and of each of the last 4 weeks.
# Counted over the dumps that exist, not from today, so a broken timer never
# ages them away. deploy.sh looks after its own expense-*.dump files.
#
# Off the instance, only when backup.env names a bucket: the dump is encrypted
# to the certificate in backup-recipient.pem (the private key is not on the
# instance, so it cannot read its own old backups) and uploaded to S3 or a
# Lightsail bucket. Bucket retention is the bucket's job. See docs/backups.md.
#
# "install" writes the files from these variables; an empty or unset one leaves
# what is already there:
#
#   BACKUP_BUCKET BACKUP_REGION           -> backup.env
#   BACKUP_RECIPIENT_CERT                 -> backup-recipient.pem
#   BACKUP_ACCESS_KEY_ID BACKUP_SECRET_ACCESS_KEY -> backup-credentials
#
# backup.env may also set BACKUP_PREFIX (object name prefix) and
# BACKUP_ENDPOINT (another S3-compatible server); edit it by hand for those.
set -euo pipefail
umask 077

cd "$(dirname "$0")"

DB=expensetrackr-db
# Used when the instance has no aws command. Pinned by digest: it is given the
# bucket's keys.
AWS_IMAGE=amazon/aws-cli:2.31.0@sha256:3b018ce74732c98acf6f1de59b3a89587cb7f9eb6ea0d1447d1779091b2bf057
KEEP_DAILY=7
KEEP_WEEKLY=4
UNIT=expensetrackr-backup
UNIT_DIR=${UNIT_DIR:-/etc/systemd/system}

# shellcheck disable=SC2032,SC2033 # "sudo docker" is the real command
docker() { sudo docker "$@"; }
die() { echo "backup: $*" >&2; exit 1; }

# --- Install ----------------------------------------------------------------
# Writes stdin to a file, only if that changes it: "check" reads backup.env's
# age as the time since the bucket was configured.
save() { # file
  cat > "$1.tmp"
  if cmp -s "$1.tmp" "$1"; then rm -f "$1.tmp"; else mv -f "$1.tmp" "$1"; fi
}

save_settings() {
  if [[ -n "${BACKUP_RECIPIENT_CERT:-}" ]]; then
    printf '%s\n' "$BACKUP_RECIPIENT_CERT" | save backup-recipient.pem
  fi
  if [[ -n "${BACKUP_ACCESS_KEY_ID:-}" && -n "${BACKUP_SECRET_ACCESS_KEY:-}" ]]; then
    printf '[default]\naws_access_key_id = %s\naws_secret_access_key = %s\n' \
      "$BACKUP_ACCESS_KEY_ID" "$BACKUP_SECRET_ACCESS_KEY" | save backup-credentials
  elif [[ -n "${BACKUP_ACCESS_KEY_ID:-}${BACKUP_SECRET_ACCESS_KEY:-}" ]]; then
    echo "warning: BACKUP_ACCESS_KEY_ID and BACKUP_SECRET_ACCESS_KEY go together; neither was saved" >&2
  fi
  if [[ -n "${BACKUP_BUCKET:-}" ]]; then
    # Keeps the lines added by hand (BACKUP_PREFIX, BACKUP_ENDPOINT).
    { printf 'BACKUP_BUCKET=%q\n' "$BACKUP_BUCKET"
      if [[ -n "${BACKUP_REGION:-}" ]]; then printf 'BACKUP_REGION=%q\n' "$BACKUP_REGION"; fi
      if [[ -f backup.env ]]; then
        grep -v -e '^BACKUP_BUCKET=' ${BACKUP_REGION:+-e '^BACKUP_REGION='} backup.env || true
      fi
    } | save backup.env
  fi
}

install_timer() {
  local unit changed=false
  save_settings
  if [[ -f backup.env ]] && ! command -v openssl >/dev/null 2>&1; then
    sudo dnf install -y openssl
  fi
  install -d -m 700 backups
  cat > backups/$UNIT.service <<UNIT_FILE
[Unit]
Description=expensetrackr database backup
Wants=network-online.target
After=network-online.target docker.service

[Service]
Type=oneshot
User=$(id -un)
ExecStart=$PWD/backup.sh
TimeoutStartSec=30min
UNIT_FILE
  cat > backups/$UNIT.timer <<UNIT_FILE
[Unit]
Description=Nightly expensetrackr database backup

[Timer]
OnCalendar=*-*-* 02:00:00 UTC
RandomizedDelaySec=1h
# A run missed while the instance was off is made up after it starts.
Persistent=true

[Install]
WantedBy=timers.target
UNIT_FILE
  for unit in $UNIT.service $UNIT.timer; do
    if ! cmp -s "backups/$unit" "$UNIT_DIR/$unit"; then
      sudo install -m 644 "backups/$unit" "$UNIT_DIR/$unit"
      changed=true
    fi
    rm -f "backups/$unit"
  done
  if [[ $changed == true ]]; then
    sudo systemctl daemon-reload
  fi
  sudo systemctl enable --now $UNIT.timer
  if [[ $changed == true ]]; then
    sudo systemctl restart $UNIT.timer
    echo "==> Installed the nightly backup timer"
  fi
  # When the timer was first installed, for "check".
  [[ -e backups/.timer-installed ]] || : > backups/.timer-installed
}

# --- Check ------------------------------------------------------------------
# By file age: two days cover the timer's random delay and one missed night.
check() {
  [[ -e backups/.timer-installed ]] || return 0
  if [[ -z $(find backups -maxdepth 1 \( -name 'nightly-*.dump' -o -name .timer-installed \) -mmin -2880) ]]; then
    echo "warning: no nightly database dump in the last 2 days (journalctl -u $UNIT)" >&2
  fi
  if [[ ! -f backup.env ]]; then
    echo "warning: no backup bucket is configured; all backups are on this instance's disk (docs/backups.md)" >&2
  elif [[ -z $(find backup.env backups/.last-upload -maxdepth 0 -mmin -2880 2>/dev/null) ]]; then
    echo "warning: no backup has been copied to the bucket in the last 2 days (journalctl -u $UNIT)" >&2
  fi
}

# --- Run --------------------------------------------------------------------
# Removes all but the newest dump of each of the last KEEP_DAILY days and
# KEEP_WEEKLY ISO weeks that have one.
prune() {
  local file stamp day week days=0 weeks=0 last_day='' last_week='' keep
  while IFS= read -r file; do
    stamp=${file#backups/nightly-}
    day=${stamp:0:8}
    [[ $day =~ ^[0-9]{8}$ ]] || continue # not named by this script
    week=$(date -u -d "$day" +%G%V) || continue
    keep=false
    if [[ $day != "$last_day" ]]; then
      last_day=$day
      days=$((days + 1))
      (( days > KEEP_DAILY )) || keep=true
    fi
    if [[ $week != "$last_week" ]]; then
      last_week=$week
      weeks=$((weeks + 1))
      (( weeks > KEEP_WEEKLY )) || keep=true
    fi
    if [[ $keep == false ]]; then
      echo "Removing old dump $file"
      rm -f "$file"
    fi
  done < <(find backups -maxdepth 1 -name 'nightly-*.dump' | sort -r)
}

# Prints the ETag of the uploaded object. The server rejects a body that does
# not match --content-md5, so a successful upload is a complete one.
put_object() { # file, key, base64 MD5
  local args=(s3api put-object --bucket "$BACKUP_BUCKET" --key "$2" --content-md5 "$3" --query ETag --output text)
  if [[ -n "${BACKUP_REGION:-}" ]]; then args+=(--region "$BACKUP_REGION"); fi
  if [[ -n "${BACKUP_ENDPOINT:-}" ]]; then args+=(--endpoint-url "$BACKUP_ENDPOINT"); fi
  # The keys are read from a file: never in a process's arguments.
  if command -v aws >/dev/null 2>&1; then
    if [[ -f backup-credentials ]]; then
      AWS_SHARED_CREDENTIALS_FILE=$PWD/backup-credentials aws "${args[@]}" --body "$1"
    else
      aws "${args[@]}" --body "$1"
    fi
  else
    local mounts=(-v "$PWD/$1:/upload:ro")
    if [[ -f backup-credentials ]]; then
      mounts+=(-v "$PWD/backup-credentials:/credentials:ro" -e AWS_SHARED_CREDENTIALS_FILE=/credentials)
    fi
    docker run --rm --network host "${mounts[@]}" "$AWS_IMAGE" "${args[@]}" --body /upload
  fi
}

upload() { # dump
  local enc=$1.cms.tmp key md5 etag
  [[ -s backup-recipient.pem ]] || die "backup-recipient.pem is missing; nothing is uploaded unencrypted"
  openssl cms -encrypt -binary -stream -aes-256-gcm -outform DER \
    -in "$1" -out "$enc" backup-recipient.pem || die "could not encrypt $1"
  key=${BACKUP_PREFIX:-}${1#backups/}.cms
  md5=$(openssl md5 -binary "$enc" | base64)
  etag=$(put_object "$enc" "$key" "$md5") || die "upload of $key to $BACKUP_BUCKET failed; the dump is kept in $PWD/$1"
  [[ ${etag//\"/} == "$(md5sum < "$enc" | cut -d' ' -f1)" ]] ||
    die "the bucket's checksum of $key does not match what was sent (ETag $etag); a bucket encrypted with SSE-KMS always fails this check, use SSE-S3"
  : > backups/.last-upload
  echo "Uploaded s3://$BACKUP_BUCKET/$key ($(stat -c %s "$enc") bytes, checksum verified)"
}

run() {
  local version file
  install -d -m 700 backups
  exec 8> .backup.lock
  flock -n 8 || die "another backup is running"
  trap 'rm -f backups/nightly-*.partial backups/nightly-*.tmp' EXIT
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM

  # Not during a deploy, which may be migrating, restoring or renaming the
  # database. Held only for the dump, so a deploy waits seconds, not for the
  # upload.
  exec 9> .deploy.lock
  flock -w "${LOCK_WAIT:-900}" 9 || die "a deploy is still running; no dump was made"
  version=$(docker exec "$DB" psql -U expense -d expense -v ON_ERROR_STOP=1 -qtAX \
    -c "SELECT coalesce(max(version), 0) FROM schema_migrations") || die "cannot read the database; no dump was made"
  file=backups/nightly-$(date -u +%Y%m%dT%H%M%SZ)-v$version.dump
  docker exec "$DB" pg_dump -U expense -d expense -Fc > "$file.partial" || die "pg_dump failed; no dump was made"
  mv "$file.partial" "$file"
  exec 9>&-
  echo "Dumped the database to $PWD/$file ($(stat -c %s "$file") bytes)"
  prune

  if [[ ! -f backup.env ]]; then
    echo "No bucket is configured (backup.env): the dump is on this instance only"
    return 0
  fi
  # shellcheck disable=SC1091
  source ./backup.env
  [[ -n "${BACKUP_BUCKET:-}" ]] || die "backup.env does not set BACKUP_BUCKET"
  upload "$file"
}

case ${1:-run} in
  run) run ;;
  install) install_timer ;;
  check) check ;;
  *) die "usage: $0 [run|install|check]" ;;
esac
