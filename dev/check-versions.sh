#!/usr/bin/env bash
# Fails when files that must name the same version disagree (issue #439):
#
#   Postgres  compose.yaml, .github/workflows/ci.yml, deploy/lightsail/deploy.sh
#   Go        go.mod (toolchain), Dockerfile (golang image)
#
# Dependabot updates only some of these places, so its pull requests fail here
# until the others are changed too. Run by `make versions-check` and CI.
#
# Usage: check-versions.sh [repository root]
set -euo pipefail
cd "${1:-$(dirname "$0")/..}"

status=0

# Prints "file:line version" for every match of the pattern, whose first group
# is the version. A file without a match is an error: a check that no longer
# finds its version would otherwise pass.
find_versions() { # file, extended regular expression
  local found
  found=$(sed -nE "/$2/{=;s/.*$2.*/\1/p;}" "$1" | paste -d ' ' - -)
  if [[ -z $found ]]; then
    echo "$1:? not-found"
    return
  fi
  sed "s|^|$1:|" <<<"$found"
}

compare() { # name, lines from find_versions
  local count
  count=$(awk '{ print $2 }' <<<"$2" | sort -u | wc -l)
  if ((count == 1)) && [[ $2 != *not-found* ]]; then
    echo "$1: $(awk 'NR == 1 { print $2 }' <<<"$2")"
    return
  fi
  echo "$1: versions differ or are missing" >&2
  sed 's/^/  /' <<<"$2" >&2
  status=1
}

compare Postgres "$(
  find_versions compose.yaml '^ *image: *postgres:([^ ]+)'
  find_versions .github/workflows/ci.yml '^ *image: *postgres:([^ ]+)'
  find_versions deploy/lightsail/deploy.sh '^PG_IMAGE=postgres:([^ ]+)'
)"
compare Go "$(
  find_versions go.mod '^toolchain go([0-9.]+)'
  find_versions Dockerfile '^FROM .*golang:([0-9.]+)'
)"

exit "$status"
