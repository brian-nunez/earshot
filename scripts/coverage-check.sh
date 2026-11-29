#!/usr/bin/env bash
#
# Runs every Go test with the race detector and coverage, then requires 100%
# statement coverage for each function in the gated packages: api, core,
# adapter, and bind. Other packages are reported but not gated; their
# external-service paths are covered by integration tests.
#
# Usage: scripts/coverage-check.sh [profile]   (default: coverage.out)
#
# Exit codes:
#   0  every gated function is fully covered
#   1  a test failed or a gated function is below 100%

set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
profile=${1:-coverage.out}
module=$(go list -m)
gated='^'"$module"'/(api|core|adapter|bind)/'

go test -race -count=1 -covermode=atomic -coverprofile="$profile" ./...

report=$(go tool cover -func="$profile")
below=$(printf '%s\n' "$report" | grep -E "$gated" | grep -v '[[:space:]]100.0%$' || true)

echo "Coverage by package (gated packages must be 100%):"
printf '%s\n' "$report" | awk -v m="$module/" '
  /^total:/ { next }
  { split($1, p, ":"); f = p[1]; sub(m, "", f); sub(/\/[^\/]+$/, "", f); pct = $NF; sub(/%/, "", pct)
    n[f]++; s[f] += pct }
  END { for (k in n) printf "  %-40s %6.1f%%\n", k, s[k] / n[k] }' | LC_ALL=C sort

if [ -n "$below" ]; then
  echo "ERROR: gated functions below 100% statement coverage:" >&2
  printf '%s\n' "$below" >&2
  exit 1
fi
echo "Every gated function has 100% statement coverage."
