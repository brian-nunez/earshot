#!/usr/bin/env bash
#
# Selects the installed Xcode whose Swift toolchain is exactly the pinned
# version, so macOS CI builds with the same Swift as Linux and local runs.
#
# Usage: scripts/select-xcode.sh <swift-version>
#
# Exit codes:
#   0  an Xcode with that Swift is selected
#   1  no installed Xcode ships that Swift
#   2  usage error

set -euo pipefail

want=${1:-}
if [ -z "$want" ]; then
  echo "usage: scripts/select-xcode.sh <swift-version>" >&2
  exit 2
fi

found=()
for app in /Applications/Xcode*.app; do
  [ -d "$app" ] || continue
  version=$(DEVELOPER_DIR="$app/Contents/Developer" xcrun swift --version 2>/dev/null | sed -n 's/.*Swift version \([0-9.]*\).*/\1/p' | head -n1)
  found+=("$app: Swift ${version:-unknown}")
  if [ "$version" = "$want" ]; then
    sudo xcode-select -s "$app/Contents/Developer"
    echo "Selected $app (Swift $version)."
    exit 0
  fi
done

echo "No installed Xcode ships Swift $want. Installed:" >&2
printf '  %s\n' "${found[@]}" >&2
echo "Update SWIFT_VERSION in make/development.mk or the runner image." >&2
exit 1
