#!/usr/bin/env bash
#
# Builds a disposable copy of the module with the patches under patches/
# applied, and prints the copy's path. Each patched module is copied from
# the module cache into the tree, patched, and wired in with a replace
# directive in the copy's go.mod. Builds that need a patched dependency
# (the Android library) run from that copy. go.mod and the working tree
# stay unchanged.
#
# Each patches/<name>/v<version>/manifest names the module and its required
# version, the files to replace with the sha256 of each original, and the
# files to add. The script fails when go.mod resolves a different version,
# an original file has a different checksum, or an added file already
# exists, so a dependency upgrade cannot silently drop or misapply a patch.
#
# Usage: dir=$(scripts/patched-tree.sh)
#
# Exit codes:
#   0  the patched tree is ready; its path is on stdout
#   1  a manifest no longer matches the resolved module

set -euo pipefail

repository_root=$(cd "$(dirname "$0")/.." && pwd)
cd "$repository_root"

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  else
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

tree="$repository_root/.tools/patched-tree"
rm -rf "$tree"
mkdir -p "$tree"

# Copy the Go source only: tracked and new files, without platform projects
# or ignored build output.
git ls-files -z --cached --others --exclude-standard -- ':!:platform/**' |
  tar --null -T - -cf - | tar -xf - -C "$tree"

for manifest in patches/*/v*/manifest; do
  [ -f "$manifest" ] || continue
  dir=$(dirname "$manifest")
  module=$(awk '$1 == "module" { print $2 }' "$manifest")
  want=$(awk '$1 == "module" { print $3 }' "$manifest")
  got=$(go list -m -f '{{.Version}}' "$module")
  if [ "$got" != "$want" ]; then
    echo "patched-tree: $manifest patches $module $want, but go.mod resolves $got." >&2
    echo "Review the patch against $got, regenerate it, or delete it if upstream fixed the bug." >&2
    exit 1
  fi
  target="$tree/third_party/$module"
  mkdir -p "$(dirname "$target")"
  # A fresh module cache, as on CI, has not extracted the module yet.
  source=$(go mod download -json "$module@$want" | sed -n 's/^[[:space:]]*"Dir": "\(.*\)",$/\1/p')
  if [ -z "$source" ] || [ ! -d "$source" ]; then
    echo "patched-tree: could not download $module@$want." >&2
    exit 1
  fi
  cp -R "$source" "$target"
  chmod -R u+w "$target"
  while read -r action file sum; do
    case "$action" in
      replace)
        actual=$(sha256 "$target/$file")
        if [ "$actual" != "$sum" ]; then
          echo "patched-tree: $module $file has sha256 $actual, want $sum." >&2
          exit 1
        fi
        ;;
      add)
        if [ -e "$target/$file" ]; then
          echo "patched-tree: $module already has $file; the patch would shadow it." >&2
          exit 1
        fi
        ;;
    esac
    cp "$dir/$file.overlay" "$target/$file"
  done < <(grep -E '^(replace|add) ' "$manifest")
  (cd "$tree" && go mod edit -replace "$module=./third_party/$module")
  echo "patched-tree: applied $dir" >&2
done

echo "$tree"
