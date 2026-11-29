#!/usr/bin/env bash
#
# Audits a git diff for changes to earshot's deterministic guardrails, or for
# newly added lint and test bypasses in Go, Swift, or Kotlin, so weakening a
# check is always a visible, explicitly approved decision.
#
# Guardrails: lint and format configs for every language, every Makefile,
# make/, scripts/, .github/, .gitignore, go.mod, AGENTS.md, the architecture
# tests and their golden files, the transcriber conformance suite, the Swift
# package manifest, and the Gradle build, version catalog, dependency
# verification, and detekt config.
#
# Bypasses, on added lines:
#   Go:     //nolint, //lint:ignore, #nosec, //go:build (except "integration"),
#           and t.Skip, t.Skipf, t.SkipNow in test files
#   Swift:  swiftlint:disable, swift-format-ignore, XCTSkip, .disabled(,
#           withKnownIssue, @unchecked Sendable, nonisolated(unsafe)
#   Kotlin: @Suppress, @SuppressLint, @SuppressWarnings, ktlint-disable,
#           @Ignore, @Disabled, Assume.
#
# Usage:
#   scripts/guardrail-check.sh [--base <ref>] [--head <ref>] [--markdown]
#
# Without --base, the base is the merge base of --head and origin/main.
#
# Exit codes:
#   0  no guardrail change or bypass, or GUARDRAIL_APPROVED=true
#   1  guardrail change or bypass without approval
#   2  usage error

set -euo pipefail

base=""
head="HEAD"
markdown=false

while [ "$#" -gt 0 ]; do
  case "$1" in
    --base) base="${2:-}"; shift 2 ;;
    --head) head="${2:-}"; shift 2 ;;
    --markdown) markdown=true; shift ;;
    -h | --help) sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "guardrail-check: unknown argument: $1" >&2; exit 2 ;;
  esac
done

if [ -z "$base" ]; then
  if git rev-parse --verify -q origin/main >/dev/null; then
    base=$(git merge-base origin/main "$head")
  elif git rev-parse --verify -q "$head~1" >/dev/null; then
    base="$head~1"
  else
    echo "guardrail-check: specify --base <ref>" >&2
    exit 2
  fi
fi

is_guardrail_file() {
  case "$1" in
    .golangci.yml | .swiftlint.yml | .swift-format | .commitlintrc.json | .gitignore | go.mod | AGENTS.md | CLAUDE.md) return 0 ;;
    Makefile | */Makefile | make/* | scripts/* | .github/*) return 0 ;;
    internal/archtest/* | driver/transcribe/transcribetest/* | driver/sqlite/testdata/* | patches/*) return 0 ;;
    platform/apple/Package.swift | platform/apple/Tests/ArchitectureTests/*) return 0 ;;
    platform/android/*.gradle.kts | platform/android/*/build.gradle.kts | platform/android/gradle/*) return 0 ;;
    platform/android/config/* | platform/android/architecture/* | platform/android/scripts/*) return 0 ;;
    platform/android/gradle.properties | platform/android/gradlew | platform/android/gradlew.bat) return 0 ;;
    platform/android/*/src/test/resources/robolectric.properties | platform/android/*lint.xml) return 0 ;;
    server/store/migrations/* | server/store/testdata/* | contract/*) return 0 ;;
    # Nested tool configs override the root ones for files beneath them.
    .editorconfig | */.editorconfig | */.swift-format | */.swiftlint.yml | */.golangci.yml | */.golangci.yaml) return 0 ;;
  esac
  return 1
}

changed_guardrails=()
while IFS= read -r file; do
  [ -z "$file" ] && continue
  if is_guardrail_file "$file"; then
    changed_guardrails+=("$file")
  fi
done < <(git diff --name-only --no-renames "$base" "$head")

go_bypass='//[[:space:]]*nolint|//[[:space:]]*lint:|#nosec|^// Code generated .* DO NOT EDIT\.$|^[[:space:]]*// \+build'
go_skip='(^|[^[:alnum:]_])[[:alnum:]_]+\.(Skip(f|Now)?\(|Short\(\))'
swift_bypass='swiftlint:disable|swift-format-ignore|XCTSkip|\.disabled\(|\.enabled\(if|withKnownIssue|@unchecked[[:space:]]+Sendable|nonisolated\(unsafe\)'
kotlin_bypass='@([[:alnum:]_]+:)?Suppress|@SuppressLint|@SuppressWarnings|ktlint-disable|@Ignore|@Disabled|@EnabledIf|@DisabledIf|Assume\.|Assumptions\.|tools:ignore'

bypass_hits=()
skip_hits=()
current_file=""

while IFS= read -r line; do
  case "$line" in
    "+++ b/"*) current_file="${line#+++ b/}"; continue ;;
    "+++ "* | "--- "*) current_file=""; continue ;;
    "+"*) ;;
    *) continue ;;
  esac
  [ -z "$current_file" ] && continue
  case "$current_file" in
    vendor/* | */vendor/* | */build/* | */.build/*) continue ;;
  esac
  added="${line#+}"
  case "$current_file" in
    *.go)
      if [[ "$added" =~ $go_bypass ]] || { [[ "$added" =~ ^[[:space:]]*//go:build ]] && [[ ! "$added" =~ ^[[:space:]]*//go:build[[:space:]]+integration[[:space:]]*$ ]]; }; then
        bypass_hits+=("$current_file: $added")
      fi
      if [[ "$current_file" == *_test.go || "$current_file" == driver/transcribe/transcribetest/* ]] && [[ "$added" =~ $go_skip ]]; then
        skip_hits+=("$current_file: $added")
      fi
      ;;
    *.swift)
      if [[ "$added" =~ $swift_bypass ]]; then
        bypass_hits+=("$current_file: $added")
      fi
      ;;
    *.kt | *.kts | *.java | *.xml)
      if [[ "$added" =~ $kotlin_bypass ]]; then
        bypass_hits+=("$current_file: $added")
      fi
      ;;
  esac
done < <(git diff --unified=0 --no-renames "$base" "$head" -- '*.go' '*.swift' '*.kt' '*.kts' '*.java' '*.xml')

if [ "${#changed_guardrails[@]}" -eq 0 ] && [ "${#bypass_hits[@]}" -eq 0 ] && [ "${#skip_hits[@]}" -eq 0 ]; then
  if [ "$markdown" = true ]; then
    echo "No guardrail changes or lint/test bypasses detected."
  else
    echo "guardrail-check: ok (no guardrail changes or bypasses)"
  fi
  exit 0
fi

trim() {
  local s="$1"
  s="${s#"${s%%[![:space:]]*}"}"
  printf '%s' "$s"
}

if [ "$markdown" = true ]; then
  cat <<'MD'
<!-- guardrail-alarm -->
## Guardrail change alarm

This pull request changes earshot's deterministic guardrails or adds a lint or test bypass.
**Do not merge until the reason for each change below is understood and accepted.**

MD
  if [ "${#changed_guardrails[@]}" -gt 0 ]; then
    echo "### Guardrail files changed"
    for f in "${changed_guardrails[@]}"; do echo "- \`$f\`"; done
    echo ""
  fi
  if [ "${#bypass_hits[@]}" -gt 0 ]; then
    echo "### Lint bypasses or build constraints added"
    for h in "${bypass_hits[@]}"; do echo "- \`$(trim "$h")\`"; done
    echo ""
  fi
  if [ "${#skip_hits[@]}" -gt 0 ]; then
    echo "### Test skips added"
    for h in "${skip_hits[@]}"; do echo "- \`$(trim "$h")\`"; done
    echo ""
  fi
  cat <<'MD'
### Reviewer checklist
1. **Why** is this rule, check, workflow, boundary, conformance test, or bypass changing?
2. Does the change **tighten** or **loosen** enforcement?
3. Once reviewed and accepted, add the `guardrail-approved` label to clear this alarm.
MD
else
  echo "ALARM: guardrail change or bypass detected"
  if [ "${#changed_guardrails[@]}" -gt 0 ]; then
    echo "  Guardrail files changed:"
    for f in "${changed_guardrails[@]}"; do echo "    - $f"; done
  fi
  if [ "${#bypass_hits[@]}" -gt 0 ]; then
    echo "  Lint bypasses or build constraints added:"
    for h in "${bypass_hits[@]}"; do echo "    - $(trim "$h")"; done
  fi
  if [ "${#skip_hits[@]}" -gt 0 ]; then
    echo "  Test skips added:"
    for h in "${skip_hits[@]}"; do echo "    - $(trim "$h")"; done
  fi
  echo "  After review, set GUARDRAIL_APPROVED=true locally or add the 'guardrail-approved' label to the pull request."
fi

if [ "${GUARDRAIL_APPROVED:-}" = "true" ]; then
  exit 0
fi
exit 1
