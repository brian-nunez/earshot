#!/usr/bin/env bash
#
# Actively fuzzes every native Go fuzz target in the module, one target at
# a time. Targets are discovered from `func Fuzz...` declarations in each
# package's test files, so a new target is fuzzed without editing this
# script. Normal `go test` runs only replay the seed corpus.
#
# Usage: scripts/fuzz.sh [package-pattern...]   (default: ./...)
#
# FUZZTIME (default 10s) is the time per target. A failing input is written
# to the package's testdata/fuzz/<target>/ directory; commit it as a
# regression seed with the fix.

set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
fuzztime=${FUZZTIME:-10s}
patterns=("$@")
[ "${#patterns[@]}" -eq 0 ] && patterns=(./...)

failed=()
count=0
while IFS=' ' read -r pkg dir; do
  for target in $(cat "$dir"/*_test.go 2>/dev/null | sed -n 's/^func \(Fuzz[A-Za-z0-9_]*\)(.*/\1/p' | LC_ALL=C sort -u); do
    count=$((count + 1))
    echo "==> $pkg $target ($fuzztime)"
    if ! go test -run='^$' -fuzz="^$target\$" -fuzztime="$fuzztime" -fuzzminimizetime=30s "$pkg"; then
      failed+=("$pkg $target")
    fi
  done
done < <(go list -f '{{.ImportPath}} {{.Dir}}' "${patterns[@]}")

echo "Fuzzed $count target(s) for $fuzztime each."
if [ "${#failed[@]}" -gt 0 ]; then
  echo "Failing fuzz targets:" >&2
  printf '  %s\n' "${failed[@]}" >&2
  exit 1
fi
