#!/usr/bin/env bash
#
# Installs and runs earshot's pinned developer and CI tools from .tools/ at
# the repository root. Make targets and GitHub Actions both go through this
# script, so every run uses the same versions. Versions are pinned in
# make/development.mk.
#
#   scripts/tools.sh install                  install the pull request Go tools
#   scripts/tools.sh golangci-lint [args...]  run pinned golangci-lint
#   scripts/tools.sh govulncheck [args...]    run pinned govulncheck
#   scripts/tools.sh deadcode [args...]       run pinned deadcode
#   scripts/tools.sh gremlins [args...]       run pinned gremlins (mutation testing)
#   scripts/tools.sh gomobile [args...]       run gomobile pinned in go.mod
#   scripts/tools.sh swiftlint [args...]      run pinned SwiftLint
#   scripts/tools.sh swift [args...]          run the pinned Swift toolchain
#                                             (native when it matches, else Docker)
#   scripts/tools.sh android-sdk              install the pinned Android SDK and
#                                             print its path
#   scripts/tools.sh versions                 print pinned tool versions
#
# Tools run in the caller's working directory.

set -euo pipefail

repository_root=$(cd "$(dirname "$0")/.." && pwd)
tools_dir="$repository_root/.tools"

pinned() {
  local value
  value=$(awk -v name="$1" '$1 == name && ($2 == "?=" || $2 == ":=" || $2 == "=") { print $3; exit }' "$repository_root/make/development.mk")
  if [ -z "$value" ]; then
    echo "tools.sh: $1 is not set in make/development.mk" >&2
    exit 1
  fi
  printf '%s' "$value"
}

GOLANGCI_LINT_VERSION=v$(pinned REQUIRED_GOLANGCI_LINT_VERSION)
GOVULNCHECK_VERSION=$(pinned GOVULNCHECK_VERSION)
DEADCODE_VERSION=$(pinned DEADCODE_VERSION)
GREMLINS_VERSION=$(pinned GREMLINS_VERSION)
SWIFT_VERSION=$(pinned SWIFT_VERSION)
SWIFTLINT_VERSION=$(pinned SWIFTLINT_VERSION)
ANDROID_CMDLINE_TOOLS_BUILD=$(pinned ANDROID_CMDLINE_TOOLS_BUILD)
ANDROID_COMPILE_SDK=$(pinned ANDROID_COMPILE_SDK)
ANDROID_BUILD_TOOLS=$(pinned ANDROID_BUILD_TOOLS)
ANDROID_NDK=$(pinned ANDROID_NDK)

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  else
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

platform() {
  local os arch
  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) echo "tools.sh: unsupported OS $(uname -s)" >&2; exit 1 ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) echo "tools.sh: unsupported architecture $(uname -m)" >&2; exit 1 ;;
  esac
  printf '%s-%s' "$os" "$arch"
}

# download fetches url into dest and fails unless its SHA-256 is want.
download() {
  local url=$1 dest=$2 want=$3 got
  curl -fsSL -o "$dest" "$url"
  got=$(sha256 "$dest")
  if [ "$got" != "$want" ]; then
    rm -f "$dest"
    echo "tools.sh: checksum mismatch for $url: got $got, want $want" >&2
    exit 1
  fi
}

# Release archive checksums for the pinned versions. Update them with the
# version in make/development.mk.
checksum() {
  case "$1" in
    golangci-lint-v2.15.0-darwin-arm64) echo d1e409481a8ca846c4bc97e781eb5cb1bd5c23353a0b3977a1cbda1b1b6447d5 ;;
    golangci-lint-v2.15.0-darwin-amd64) echo 767b899a28285e88ded2823d5dcc4bc5ef681173eb2d80f029a7b17ee4ece3b8 ;;
    golangci-lint-v2.15.0-linux-arm64) echo b4d8f17068b35ee6060cc2f69a16fb48740d706fbba81661c318649c114a6998 ;;
    golangci-lint-v2.15.0-linux-amd64) echo 9b7fe6a6bf6334b98decf8d86b11415ea7889afdabdd1959fdce23af2a9ebcea ;;
    swiftlint-0.65.1-linux-amd64) echo caeed6f4a679c35539ffaf124f6c4ab4a8416917f7d8796279dc52b74026059d ;;
    swiftlint-0.65.1-linux-arm64) echo 9ffa52f478e6d8eb485d37d14715ffac90abc81c58f3370d598bf75be05605f8 ;;
    swiftlint-0.65.1-darwin-arm64 | swiftlint-0.65.1-darwin-amd64) echo c1e429b0599cf1b516f369a2d9ec04eaf0e436f3c12b637df8851fa52ff694d0 ;;
    cmdline-tools-16111833-linux-amd64 | cmdline-tools-16111833-linux-arm64) echo 0877a1d048fe4a24efe2eff536ca4223f7adeb58648bb81909d33c446918cfa8 ;;
    cmdline-tools-16111833-darwin-arm64) echo 58da8f215781cc0208743e88b65ae259780c55e7eb40e50373d377cf369232d6 ;;
    cmdline-tools-16111833-darwin-amd64) echo 7e601c04e7173754b3d051a87bb4c3a8243c65a9d7bfa9356ed6499fb8953fa3 ;;
    *) return 1 ;;
  esac
}

pinned_checksum() {
  if ! checksum "$1"; then
    echo "tools.sh: no pinned checksum for $1; add it to scripts/tools.sh" >&2
    exit 1
  fi
}

ensure_golangci_lint() {
  local bin="$tools_dir/golangci-lint-$GOLANGCI_LINT_VERSION"
  [ -x "$bin" ] && return 0
  local p want name work
  p=$(platform)
  want=$(pinned_checksum "golangci-lint-$GOLANGCI_LINT_VERSION-$p")
  name="golangci-lint-${GOLANGCI_LINT_VERSION#v}-$p"
  mkdir -p "$tools_dir"
  work=$(mktemp -d "$tools_dir/.golangci-lint.XXXXXX")
  download "https://github.com/golangci/golangci-lint/releases/download/$GOLANGCI_LINT_VERSION/$name.tar.gz" "$work/$name.tar.gz" "$want"
  tar -xzf "$work/$name.tar.gz" -C "$work"
  mv "$work/$name/golangci-lint" "$bin"
  chmod +x "$bin"
  rm -rf "$work"
}

ensure_swiftlint() {
  local bin="$tools_dir/swiftlint-$SWIFTLINT_VERSION"
  [ -x "$bin" ] && return 0
  local p want asset member work
  p=$(platform)
  want=$(pinned_checksum "swiftlint-$SWIFTLINT_VERSION-$p")
  case "$p" in
    # The dynamic Linux build needs the Swift toolchain's SourceKit, which
    # custom rules use; run_swiftlint runs it inside the Swift image.
    linux-*) asset="swiftlint_linux_${p#linux-}.zip" member=swiftlint ;;
    darwin-*) asset=portable_swiftlint.zip member=swiftlint ;;
  esac
  mkdir -p "$tools_dir"
  work=$(mktemp -d "$tools_dir/.swiftlint.XXXXXX")
  download "https://github.com/realm/SwiftLint/releases/download/$SWIFTLINT_VERSION/$asset" "$work/$asset" "$want"
  unzip -q "$work/$asset" -d "$work"
  mv "$work/$member" "$bin"
  chmod +x "$bin"
  rm -rf "$work"
}

ensure_go_tool() {
  local name=$1 pkg=$2 version=$3
  local bin="$tools_dir/$name-$version"
  [ -x "$bin" ] && return 0
  local work
  mkdir -p "$tools_dir"
  work=$(mktemp -d "$tools_dir/.$name.XXXXXX")
  # Install from the module proxy outside this module, as a consumer would.
  (cd "$work" && GOWORK=off GOFLAGS=-mod=mod GOBIN="$work" go install "$pkg@$version")
  mv "$work/$name" "$bin"
  rm -rf "$work"
}

android_sdk_dir="$tools_dir/android-sdk-$ANDROID_CMDLINE_TOOLS_BUILD"

ensure_android_sdk() {
  local stamp="$android_sdk_dir/.installed-$ANDROID_COMPILE_SDK-$ANDROID_BUILD_TOOLS-$ANDROID_NDK"
  [ -f "$stamp" ] && return 0
  local p want os asset work
  p=$(platform)
  if [ ! -x "$android_sdk_dir/cmdline-tools/latest/bin/android" ]; then
    want=$(pinned_checksum "cmdline-tools-$ANDROID_CMDLINE_TOOLS_BUILD-$p")
    case "$p" in
      linux-*) os=linux ;;
      darwin-arm64) os=mac_arm64 ;;
      darwin-amd64) os=mac_x86_64 ;;
    esac
    asset="commandlinetools-$os-${ANDROID_CMDLINE_TOOLS_BUILD}_latest.zip"
    mkdir -p "$android_sdk_dir/cmdline-tools"
    work=$(mktemp -d "$tools_dir/.android.XXXXXX")
    download "https://dl.google.com/android/repository/$asset" "$work/$asset" "$want"
    unzip -q "$work/$asset" -d "$work"
    rm -rf "$android_sdk_dir/cmdline-tools/latest"
    mv "$work/cmdline-tools" "$android_sdk_dir/cmdline-tools/latest"
    rm -rf "$work"
  fi
  # The Android CLI replaces sdkmanager. It verifies each package against
  # the checksum in Google's repository manifest.
  "$android_sdk_dir/cmdline-tools/latest/bin/android" --no-metrics --sdk="$android_sdk_dir" sdk install \
    "platform-tools" \
    "platforms;android-$ANDROID_COMPILE_SDK" \
    "build-tools;$ANDROID_BUILD_TOOLS" \
    "ndk;$ANDROID_NDK" >/dev/null
  touch "$stamp"
}

ensure() {
  case "$1" in
    golangci-lint) ensure_golangci_lint ;;
    govulncheck) ensure_go_tool govulncheck golang.org/x/vuln/cmd/govulncheck "$GOVULNCHECK_VERSION" ;;
    deadcode) ensure_go_tool deadcode golang.org/x/tools/cmd/deadcode "$DEADCODE_VERSION" ;;
    gremlins) ensure_go_tool gremlins github.com/go-gremlins/gremlins/cmd/gremlins "$GREMLINS_VERSION" ;;
    swiftlint) ensure_swiftlint ;;
    android-sdk) ensure_android_sdk ;;
    *) echo "tools.sh: unknown tool '$1'" >&2; exit 2 ;;
  esac
}

version_of() {
  case "$1" in
    golangci-lint) echo "$GOLANGCI_LINT_VERSION" ;;
    govulncheck) echo "$GOVULNCHECK_VERSION" ;;
    deadcode) echo "$DEADCODE_VERSION" ;;
    gremlins) echo "$GREMLINS_VERSION" ;;
    swiftlint) echo "$SWIFTLINT_VERSION" ;;
  esac
}

# run_swiftlint runs pinned SwiftLint. On Linux it runs inside the pinned
# Swift image, which provides the SourceKit library its custom rules need.
run_swiftlint() {
  local bin="$tools_dir/swiftlint-$SWIFTLINT_VERSION"
  if [ "$(uname -s)" != Linux ]; then
    exec "$bin" "$@"
  fi
  if ! command -v docker >/dev/null 2>&1; then
    echo "tools.sh: SwiftLint on Linux needs Docker for the Swift $SWIFT_VERSION runtime" >&2
    exit 1
  fi
  local rel
  rel=$(realpath --relative-to="$repository_root" "$PWD")
  exec docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp \
    -v "$repository_root:/src" -w "/src/$rel" \
    "swift:$SWIFT_VERSION-noble" "/src/.tools/swiftlint-$SWIFTLINT_VERSION" "$@"
}

# run_swift runs the pinned Swift toolchain: the native one when its version
# matches, otherwise the official swift image with the repository mounted.
run_swift() {
  if command -v swift >/dev/null 2>&1 && swift --version 2>/dev/null | grep -q "Swift version $SWIFT_VERSION "; then
    exec swift "$@"
  fi
  if ! command -v docker >/dev/null 2>&1; then
    echo "tools.sh: Swift $SWIFT_VERSION is required; install it or Docker" >&2
    exit 1
  fi
  local rel
  rel=$(realpath --relative-to="$repository_root" "$PWD")
  exec docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp \
    -v "$repository_root:/src" -w "/src/$rel" \
    "swift:$SWIFT_VERSION-noble" swift "$@"
}

cmd=${1:-}
if [ -z "$cmd" ]; then
  echo "usage: scripts/tools.sh [install|golangci-lint|govulncheck|deadcode|gremlins|gomobile|swiftlint|swift|android-sdk|versions] [args...]" >&2
  exit 2
fi
shift

case "$cmd" in
  install)
    # gremlins, SwiftLint, and the Android SDK install on first use.
    for tool in golangci-lint govulncheck deadcode; do
      ensure "$tool"
    done
    ;;
  golangci-lint | govulncheck | deadcode | gremlins)
    ensure "$cmd"
    exec "$tools_dir/$cmd-$(version_of "$cmd")" "$@"
    ;;
  swiftlint)
    ensure swiftlint
    run_swiftlint "$@"
    ;;
  gomobile)
    # gomobile finds gobind on PATH; both come from the go.mod tool directives.
    mkdir -p "$tools_dir/gomobile-bin"
    (cd "$repository_root" && GOBIN="$tools_dir/gomobile-bin" go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind)
    # gomobile's work tree is large; keep it out of a size-limited /tmp.
    mkdir -p "$tools_dir/tmp"
    TMPDIR="$tools_dir/tmp" GOTMPDIR="$tools_dir/tmp" PATH="$tools_dir/gomobile-bin:$PATH" \
      exec "$tools_dir/gomobile-bin/gomobile" "$@"
    ;;
  swift)
    run_swift "$@"
    ;;
  android-sdk)
    ensure android-sdk
    echo "$android_sdk_dir"
    ;;
  versions)
    for tool in golangci-lint govulncheck deadcode gremlins swiftlint; do
      echo "$tool=$(version_of "$tool")"
    done
    echo "swift=$SWIFT_VERSION"
    echo "android-sdk=cmdline-tools-$ANDROID_CMDLINE_TOOLS_BUILD platform-$ANDROID_COMPILE_SDK build-tools-$ANDROID_BUILD_TOOLS ndk-$ANDROID_NDK"
    ;;
  *)
    echo "tools.sh: unknown command '$cmd'" >&2
    exit 2
    ;;
esac
