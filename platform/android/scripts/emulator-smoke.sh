#!/usr/bin/env bash
#
# Boots a headless Android emulator and runs the :bridge instrumented smoke
# test on it. `make emulator-smoke` calls this script with the pins below
# set; run it through make.
#
# Required environment:
#   ANDROID_SDK              SDK root from scripts/tools.sh android-sdk
#   EMULATOR_VERSION         emulator package version, such as 37.3.10
#   SYSTEM_IMAGE_API         system image API level, such as 36
#   SYSTEM_IMAGE_TAG         system image tag, such as google_apis
#   SYSTEM_IMAGE_VERSION     system image package version, such as 7.0.0
#   TOOLS_DIR                repository .tools directory
#   BOOT_TIMEOUT             seconds to wait for boot to complete
#   GRADLE_FLAGS             extra Gradle flags, may be empty
#
# The AVD and temporary files stay under TOOLS_DIR. The emulator gets a
# fixed console port, and ANDROID_SERIAL points Gradle at it alone. The
# emulator is always stopped on exit, and so is the adb server when this
# script started it. The run fails unless at least one test ran and none
# failed.

set -euo pipefail

: "${ANDROID_SDK:?}" "${EMULATOR_VERSION:?}" "${SYSTEM_IMAGE_API:?}" "${SYSTEM_IMAGE_TAG:?}"
: "${SYSTEM_IMAGE_VERSION:?}" "${TOOLS_DIR:?}" "${BOOT_TIMEOUT:?}"
GRADLE_FLAGS=${GRADLE_FLAGS:-}

android_root=$(cd "$(dirname "$0")/.." && pwd)

case "$(uname -m)" in
  x86_64 | amd64) abi=x86_64 ;;
  aarch64 | arm64) abi=arm64-v8a ;;
  *) echo "emulator-smoke: unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac
image="system-images;android-$SYSTEM_IMAGE_API;$SYSTEM_IMAGE_TAG;$abi"
avd=earshot-smoke-$SYSTEM_IMAGE_API-$SYSTEM_IMAGE_TAG-$abi-$SYSTEM_IMAGE_VERSION
console_port=5584
serial=emulator-$console_port

export ANDROID_HOME=$ANDROID_SDK
export ANDROID_SDK_ROOT=$ANDROID_SDK
export ANDROID_AVD_HOME=$TOOLS_DIR/android-avd
export ANDROID_SERIAL=$serial
export TMPDIR=$TOOLS_DIR/tmp
mkdir -p "$ANDROID_AVD_HOME" "$TMPDIR"

adb=$ANDROID_SDK/platform-tools/adb

# The Android CLI verifies each package against the checksum in Google's
# repository manifest. The stamp skips the install once these pins are in.
stamp="$ANDROID_SDK/.installed-emulator-$EMULATOR_VERSION-$SYSTEM_IMAGE_API-$SYSTEM_IMAGE_TAG-$abi-$SYSTEM_IMAGE_VERSION"
if [ ! -f "$stamp" ]; then
  echo "Installing emulator $EMULATOR_VERSION and $image $SYSTEM_IMAGE_VERSION..."
  "$ANDROID_SDK/cmdline-tools/latest/bin/android" --no-metrics --sdk="$ANDROID_SDK" sdk install \
    "emulator@$EMULATOR_VERSION" "$image@$SYSTEM_IMAGE_VERSION" >/dev/null
  touch "$stamp"
fi

if [ ! -f "$ANDROID_AVD_HOME/$avd.ini" ]; then
  echo "Creating AVD $avd..."
  echo no | "$ANDROID_SDK/cmdline-tools/latest/bin/avdmanager" --silent create avd \
    --name "$avd" --package "$image" --device pixel_6 --force >/dev/null
fi

emulator_pid=
started_adb=false
cleanup() {
  local status=$?
  if [ -n "$emulator_pid" ] && kill -0 "$emulator_pid" 2>/dev/null; then
    echo "Stopping emulator..."
    "$adb" -s "$serial" emu kill >/dev/null 2>&1 || true
    for _ in $(seq 1 30); do
      kill -0 "$emulator_pid" 2>/dev/null || break
      sleep 1
    done
    kill -9 "$emulator_pid" 2>/dev/null || true
    wait "$emulator_pid" 2>/dev/null || true
  fi
  if [ "$started_adb" = true ]; then
    "$adb" kill-server >/dev/null 2>&1 || true
  fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if "$adb" start-server 2>&1 | grep -q 'starting now'; then
  started_adb=true
fi
if "$adb" -s "$serial" get-state >/dev/null 2>&1; then
  echo "emulator-smoke: $serial is already running; stop it first" >&2
  exit 1
fi

echo "Booting $avd on $serial..."
# Logs go under build/, which CI uploads when the run fails.
logs=$android_root/build/emulator-smoke
mkdir -p "$logs"
log=$logs/emulator.log
"$ANDROID_SDK/emulator/emulator" -avd "$avd" -port "$console_port" \
  -no-window -no-audio -no-boot-anim -gpu swiftshader_indirect \
  -no-snapshot -wipe-data -memory 2048 >"$log" 2>&1 &
emulator_pid=$!

deadline=$((SECONDS + BOOT_TIMEOUT))
until [ "$("$adb" -s "$serial" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ]; do
  if ! kill -0 "$emulator_pid" 2>/dev/null; then
    echo "emulator-smoke: emulator exited during boot; log follows" >&2
    cat "$log" >&2
    exit 1
  fi
  if [ "$SECONDS" -ge "$deadline" ]; then
    echo "emulator-smoke: boot did not complete within ${BOOT_TIMEOUT}s; log tail follows" >&2
    tail -n 50 "$log" >&2
    exit 1
  fi
  sleep 2
done
echo "Booted in $((SECONDS - deadline + BOOT_TIMEOUT))s."

cd "$android_root"
read -r -a gradle_flags <<<"$GRADLE_FLAGS"
results=$android_root/bridge/build/outputs/androidTest-results/connected/debug
rm -f "$results"/TEST-*.xml
gradle_status=0
./gradlew --console=plain "${gradle_flags[@]}" :bridge:connectedDebugAndroidTest || gradle_status=$?

# Gradle can succeed without running a test when it loses the device, so
# the result files decide. Each suite line carries its counts.
summary=$(cat "$results"/TEST-*.xml 2>/dev/null | grep -o '<testsuites [^>]*>' || true)
count() { printf '%s\n' "$summary" | sed -n "s/.* $1=\"\([0-9]*\)\".*/\1/p" | awk '{ n += $1 } END { print n + 0 }'; }
tests=$(count tests)
failed=$(( $(count failures) + $(count errors) ))
echo "Instrumented tests: $tests run, $failed failed."
if [ "$gradle_status" -ne 0 ] || [ "$tests" -eq 0 ] || [ "$failed" -ne 0 ]; then
  "$adb" -s "$serial" logcat -d >"$logs/logcat.txt" 2>&1 || true
  echo "emulator-smoke: smoke test failed; crash log follows, full logcat in $logs/logcat.txt" >&2
  "$adb" -s "$serial" logcat -d -b crash >&2 || true
  exit 1
fi
