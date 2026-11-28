#!/usr/bin/env bash
#
# Reports mutation-test efficacy with pinned gremlins for the given package
# directories. gremlins copies the whole module for each run, so this script
# runs it on a lean copy of the Go source (tracked and new files, without
# .tools/, platform/, or other ignored output) in a cache directory outside
# the repository.
#
# Usage: scripts/mutation.sh <package-dir>...   (e.g. api core adapter)
#
# Fails below 90% test efficacy. The baseline on 2026-11-28 was 100% for api
# and adapter and 94.8% for core, where every survivor is an equivalent
# mutant (saturating converters, the capped backoff loop) or the 2 GiB WAV
# guard.

set -euo pipefail

repository_root=$(cd "$(dirname "$0")/.." && pwd)
cd "$repository_root"
if [ "$#" -eq 0 ]; then
  echo "usage: scripts/mutation.sh <package-dir>..." >&2
  exit 2
fi

work=$(mktemp -d "${XDG_CACHE_HOME:-$HOME/.cache}/earshot-mutation.XXXXXX")
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/src" "$work/tmp"

git ls-files -z --cached --others --exclude-standard -- ':!:platform/**' |
  tar --null -T - -cf - | tar -xf - -C "$work/src"

for dir in "$@"; do
  echo "Mutation testing $dir..."
  # -count=1 keeps the coverage run out of the test cache, because gremlins
  # scales each mutant's timeout from it.
  (cd "$work/src" && TMPDIR="$work/tmp" GOFLAGS=-count=1 \
    "$repository_root/scripts/tools.sh" gremlins unleash --timeout-coefficient 20 --threshold-efficacy 90 \
    --exclude-files '(_test\.go|transcribetest/)' "./$dir")
done
