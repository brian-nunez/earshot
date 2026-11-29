#!/usr/bin/env bash
#
# Fails when any Go, Swift, Kotlin, or Java file in the repository (tracked
# or new, excluding ignored build output) suppresses a linter or skips a
# test. Findings are fixed in the code, or, when a rule truly does not
# apply, excluded in the tool's config with a comment and a narrow scope,
# where the guardrail audit sees the change.

set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

files() {
  git ls-files -z --cached --others --exclude-standard -- "$@" ':!:vendor/**' ':!:**/vendor/**'
}

scan() {
  local pattern=$1
  shift
  files "$@" | xargs -0 -r grep -nE "$pattern" || true
}

hits=$(
  scan '//[[:space:]]*nolint|//[[:space:]]*lint:|#nosec|^// Code generated .* DO NOT EDIT\.$|^[[:space:]]*// \+build' '*.go'
  scan '(^|[^[:alnum:]_])[[:alnum:]_]+\.(Skip(f|Now)?\(|Short\(\))' '*_test.go' 'driver/transcribe/transcribetest/*.go'
  scan 'swiftlint:disable|swift-format-ignore|XCTSkip|\.disabled\(|\.enabled\(if|withKnownIssue' '*.swift'
  # Concurrency escapes are allowed only in EarshotGoBinding, which wraps
  # the thread-safe gomobile engine; the compiler cannot see its locking.
  # guardrail-check.sh still raises an alarm for each new one there.
  scan '@unchecked[[:space:]]+Sendable|nonisolated\(unsafe\)' '*.swift' ':!:platform/apple/Sources/EarshotGoBinding/**'
  scan '@([[:alnum:]_]+:)?Suppress|@SuppressLint|@SuppressWarnings|ktlint-disable|@Ignore|@Disabled|@EnabledIf|@DisabledIf|Assume\.|Assumptions\.' '*.kt' '*.kts' '*.java'
  scan 'tools:ignore' 'platform/android/*.xml'
  # Build settings that turn a failing check into a passing one.
  scan 'ignoreFailures([[:space:]]*=[[:space:]]*true|\.set\(true\))|abortOnError[[:space:]]*=[[:space:]]*false|warningsAsErrors[[:space:]]*=[[:space:]]*false|allWarningsAsErrors\.set\(false\)|<trusted-artifacts>|dependency[-.]verification[=[:space:]]+(off|lenient)' \
    'platform/android/*.kts' 'platform/android/*.properties' 'platform/android/*.xml' 'platform/android/*.yml'
)

if [ -n "$hits" ]; then
  printf '%s\n' "$hits"
  echo "ERROR: lint suppressions or test skips found. Fix the code, or add a scoped, commented exclusion to the tool's config." >&2
  exit 1
fi

echo "No lint suppressions or test skips."
