#!/usr/bin/env bash
# `make versions-check`: the versions that are written in more than one file
# must be the same.
#
#   Postgres  compose.yaml, every use in .github/workflows/, and PG_IMAGE in
#             deploy/lightsail/deploy.sh
#   Caddy     deploy test Dockerfile and CADDY_IMAGE in deploy/lightsail/deploy.sh
#   Go        `toolchain` in go.mod (else `go`) and the golang image in the Dockerfile
#
# Finding no version where one is expected is also a failure, so that a renamed
# file or a reworded line cannot pass unnoticed. Image digests (@sha256:...)
# are allowed and not compared.
#
#   dev/check-versions.sh [repository root]
set -euo pipefail

cd "${1:-$(dirname "$0")/..}"

failed=0
fail() {
  echo "versions-check: $*" >&2
  failed=1
}

# The file without its comments, keeping the line numbers.
code() { sed -E 's/(^|[[:space:]])#.*//' "$1"; }

# "file:line tag" for each postgres image a file names. An image without a tag
# is "latest". postgres:// URLs are not images.
postgres_images() {
  code "$1" | awk -v file="$1" '
    {
      line = $0
      if (line ~ /image:[ \t]*["\047]?(docker\.io\/)?(library\/)?postgres["\047]?[ \t]*$/)
        print file ":" NR " latest"
      while (match(line, /(^|[^A-Za-z0-9_.-])postgres:[A-Za-z0-9_$][^ \t"\047@]*/)) {
        tag = substr(line, RSTART, RLENGTH)
        sub(/.*postgres:/, "", tag)
        print file ":" NR " " tag
        line = substr(line, RSTART + RLENGTH)
      }
    }'
}

# Postgres. compose.yaml, ci.yml and deploy.sh must each name a version; other
# workflows may.
found=""
seen=" "
for file in compose.yaml .github/workflows/ci.yml deploy/lightsail/deploy.sh .github/workflows/*.yml .github/workflows/*.yaml; do
  # ci.yml is both named and matched by the pattern.
  case "$seen" in *" $file "*) continue ;; esac
  seen+="$file "
  # A pattern that matched nothing.
  [[ $file != *'*'* ]] || continue
  if [ ! -f "$file" ]; then
    fail "$file is missing; update dev/check-versions.sh if it moved"
    continue
  fi
  if [ "$file" = deploy/lightsail/deploy.sh ]; then
    # Only the setting: the rest of the script uses "$PG_IMAGE".
    images=$(code "$file" | sed -nE "s|^PG_IMAGE=[\"']?postgres:([^\"'@[:space:]]+).*|\1|p" | sed "s|^|$file:PG_IMAGE |")
  else
    images=$(postgres_images "$file")
  fi
  # A tag from an expression cannot be compared here.
  if [[ $images == *'$'* ]]; then
    fail "$file takes a Postgres version from a variable; write it out (postgres:<version>)"
    continue
  fi
  if [ -n "$images" ]; then
    found+="$images"$'\n'
  else
    case "$file" in
      compose.yaml | .github/workflows/ci.yml | deploy/lightsail/deploy.sh)
        fail "no Postgres version found in $file" ;;
    esac
  fi
done
if [ "$(printf '%s' "$found" | awk '{ print $2 }' | sort -u | wc -l)" -gt 1 ]; then
  fail "the Postgres versions differ. Give all of these the same one:"
  printf '%s' "$found" | awk '{ print "  " $1 "  postgres:" $2 }' >&2
  echo "  A new major version also needs a dump and restore of existing data; it is not a version bump." >&2
fi

# Caddy. Dependabot can read the deploy test's Dockerfile.
stub=deploy/lightsail/test/stub/Dockerfile
deploy=deploy/lightsail/deploy.sh
test_caddy=$(sed -nE 's/^FROM (caddy:[^@[:space:]]+)(@[^[:space:]]+)? AS caddy$/\1/p' "$stub")
server_caddy=$(sed -nE 's/^CADDY_IMAGE=(caddy:[^@[:space:]]+).*$/\1/p' "$deploy")
if [[ -z $test_caddy || -z $server_caddy || $test_caddy != "$server_caddy" ]]; then
  fail "Caddy versions must match: $stub has ${test_caddy:-no tag}, $deploy has CADDY_IMAGE=${server_caddy:-no tag}"
fi

# Go.
toolchain=""
[ ! -f go.mod ] || toolchain=$(sed -nE 's/^toolchain go([^[:space:]]+).*/\1/p' go.mod)
# Go tools remove the toolchain line when it equals the go line.
[ -n "$toolchain" ] || [ ! -f go.mod ] || toolchain=$(sed -nE 's/^go ([^[:space:]]+).*/\1/p' go.mod)
[ -n "$toolchain" ] || fail "no \`toolchain\` or \`go\` line found in go.mod"
images=""
[ ! -f Dockerfile ] || images=$(sed -nE 's#^FROM[[:space:]]+(--[^[:space:]]+[[:space:]]+)*(docker\.io/)?(library/)?golang:([^@[:space:]]+).*#\4#p' Dockerfile)
[ -n "$images" ] || fail "no golang image found in Dockerfile"
if [ -n "$toolchain" ]; then
  for tag in $images; do
    # 1.27.5-alpine is Go 1.27.5.
    [ "${tag%%-*}" = "$toolchain" ] ||
      fail "Go versions differ: go.mod has go$toolchain, Dockerfile builds with golang:$tag. Change the one that is behind."
  done
fi

[ "$failed" = 0 ] || exit 1
echo "versions-check: Postgres, Caddy and Go versions agree"
