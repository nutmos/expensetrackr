#!/usr/bin/env bash
# Checks which database dumps are kept, without Docker: the pruning code is
# taken out of deploy.sh (the dumps made before a deploy) and backup.sh (the
# nightly ones) and run on empty files with chosen names. Needs GNU date.
set -euo pipefail

SRC=$(cd "$(dirname "$0")/.." && pwd)
die() { echo "FAIL setup: $*" >&2; exit 1; }

# The code under test, as the scripts have it.
DEPLOY_RULE=$(sed -n '/^if \[\[ -d backups \]\]; then$/,/^fi$/p' "$SRC/deploy.sh")
[[ $DEPLOY_RULE == *awk* ]] || die "cannot find the dump pruning in deploy.sh"
DEPLOY_KEEP=$(grep -E '^(KEEP_BACKUPS|KEEP_BACKUP_DAYS|MAX_BACKUPS)=[0-9]+$' "$SRC/deploy.sh")
PRUNE=$(sed -n '/^prune() {$/,/^}$/p' "$SRC/backup.sh")
[[ -n $PRUNE ]] || die "cannot find prune() in backup.sh"
NIGHTLY_KEEP=$(grep -E '^(KEEP_DAILY|KEEP_WEEKLY)=[0-9]+$' "$SRC/backup.sh")

# The table below is written for these numbers.
[[ $(echo $DEPLOY_KEEP) == "KEEP_BACKUPS=5 KEEP_BACKUP_DAYS=7 MAX_BACKUPS=40" ]] || die "deploy.sh's limits changed; update this table"
[[ $(echo $NIGHTLY_KEEP) == "KEEP_DAILY=7 KEEP_WEEKLY=4" ]] || die "backup.sh's limits changed; update this table"

# Left behind: empty files in the temporary directory.
TMP=$(mktemp -d "${TMPDIR:-/tmp}/expensetrackr-retention-test.XXXXXX")
status=0

ago() { date -u -d "$1 days ago" +%Y%m%d; } # days
# Runs a rule on the files of $KEPT and $REMOVED, then compares what is left.
check() { # case name, script
  local dir=$TMP/${1//[^a-z0-9]/-} file expected actual
  mkdir -p "$dir/backups"
  for file in "${KEPT[@]}" "${REMOVED[@]}"; do : >"$dir/backups/$file"; done
  (cd "$dir" && bash -euo pipefail -c "$2" >/dev/null) || { echo "FAIL $1: the pruning failed"; status=1; return; }
  expected=$(printf '%s\n' "${KEPT[@]}" | sort)
  actual=$(find "$dir/backups" -type f -printf '%f\n' | sort)
  if [[ $expected == "$actual" ]]; then
    echo "PASS $1"
  else
    echo "FAIL $1: expected (<) and kept (>) differ"
    diff <(echo "$expected") <(echo "$actual") || true
    status=1
  fi
}
deploy_case() { check "$1" "$DEPLOY_KEEP"$'\n'"$DEPLOY_RULE"; }
nightly_case() { check "$1" "$NIGHTLY_KEEP"$'\n'"$PRUNE"$'\n'prune; }

pre() { echo "expense-$(ago "$1")T120000Z-v${2:-16}-${3:-sha-abc1234}.dump"; } # days ago, schema, tag

# --- deploy.sh: the newest 5 always, up to 40 of the last 7 days -------------
KEPT=("$(pre 100)" "$(pre 200)" "$(pre 300)") REMOVED=()
deploy_case "deploy: fewer than five are kept however old"

KEPT=("$(pre 30)" "$(pre 31)" "$(pre 32)" "$(pre 33)" "$(pre 34)") REMOVED=("$(pre 35)" "$(pre 36)")
deploy_case "deploy: only the newest five of the old ones"

KEPT=() REMOVED=("$(pre 8)" "$(pre 20)")
for i in 0 1 2 3 4 5 6; do KEPT+=("$(pre "$i")"); done
deploy_case "deploy: all of the last seven days, none older"

# Dumps named before the tag was added count the same.
KEPT=("expense-$(ago 30)T120000Z-v15.dump" "$(pre 31 16 unknown)" "$(pre 32)" "$(pre 33)" "$(pre 34)")
REMOVED=("expense-$(ago 35)T120000Z-v15.dump")
deploy_case "deploy: old and new names together"

KEPT=() REMOVED=()
for i in $(seq -w 0 39); do KEPT+=("expense-$(ago 1)T1200${i}Z-v16-sha-abc1234.dump"); done
for i in $(seq -w 0 4); do REMOVED+=("expense-$(ago 2)T1200${i}Z-v16-sha-abc1234.dump"); done
deploy_case "deploy: never more than forty"

KEPT=("nightly-$(ago 90)T020000Z-v16.dump" "$(pre 90)") REMOVED=()
deploy_case "deploy: nightly dumps are left alone"

# --- backup.sh: newest of the last 7 days and of the last 4 weeks that have one
# Fixed dates: it counts the dumps there are, not from today. 2026-06-01 is a
# Monday.
night() { echo "nightly-202606$1T${2:-020000}Z-v16.dump"; } # day of June, time

KEPT=("$(night 10 230000)") REMOVED=("$(night 10 020000)")
nightly_case "nightly: one for each day"

KEPT=() REMOVED=()
for d in 22 23 24 25 26 27 28; do KEPT+=("$(night "$d")"); done
# The newest of each of the three weeks before (Sundays), and nothing else.
KEPT+=("$(night 21)" "$(night 14)" "$(night 07)")
REMOVED+=("$(night 20)" "$(night 15)" "$(night 13)" "$(night 08)" "$(night 06)" "$(night 01)")
nightly_case "nightly: seven days and four weeks"

KEPT=("$(night 01)" "$(night 02)") REMOVED=()
nightly_case "nightly: a stopped timer never ages them away"

KEPT=("expense-20200101T000000Z-v15.dump" "nightly-by-hand.dump" "$(night 01)") REMOVED=()
nightly_case "nightly: other files are left alone"

exit "$status"
