#!/bin/sh
# Run the pack check of this repository on a pack folder, with no server.
#
#   check-pack.sh <pack-folder> ['{"input.key":"value"}']
#
# The JSON gives a value for each required input that has no default.
# Secrets get placeholder values. Set PACKCHECK_FOLDER=1 to skip the archive
# rules, for example for a built-in pack with files that an upload refuses.
# Needs Go and a checkout of the OpenNeko repository.
set -eu

if [ $# -lt 1 ] || [ ! -d "$1" ]; then
  echo "usage: check-pack.sh <pack-folder> ['{\"input.key\":\"value\"}']" >&2
  exit 2
fi

here=$(cd "$(dirname "$0")" && pwd)
repo=$(git -C "$here" rev-parse --show-toplevel)
pack=$(cd "$1" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

printf '{"Replace":{"%s":"%s"}}' \
  "$repo/apps/openneko/internal/webfront/zz_packcheck_test.go" \
  "$here/packcheck_test.go" > "$work/overlay.json"

cd "$repo/apps/openneko"
status=0
output=$(PACKCHECK_DIR="$pack" PACKCHECK_INPUTS="${2:-}" PACKCHECK_FOLDER="${PACKCHECK_FOLDER:-}" \
  go test -overlay "$work/overlay.json" -count=1 -run '^TestPackCheckFolder$' -v ./internal/webfront 2>&1) || status=$?

result=$(printf '%s\n' "$output" | grep -o 'PACK CHECK.*' || true)
if [ -n "$result" ]; then
  printf '%s\n' "$result"
else
  printf '%s\n' "$output" | tail -20
fi
exit "$status"
