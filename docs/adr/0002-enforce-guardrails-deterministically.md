# 0002. Enforce guardrails deterministically in every language

- Status: Accepted
- Date: 2026-11-28
- Deciders: Brian Nunez

## Context

Much of earshot is written with coding agents. Reviews cannot catch every
layer leak, suppressed lint finding, or skipped test by reading diffs.

## Decision

Rules live in code that fails the build, in Go, Swift, and Kotlin:

- Pinned tools in `make/development.mk` and Gradle's version catalog, run
  only through `scripts/tools.sh`, the same locally and in CI.
- Strict linters and formatters with no suppression comments in any
  language. `scripts/check-no-bypass.sh` fails on any suppression or skip.
- Architecture tests per language: `internal/archtest` for Go,
  `ArchitectureTests` for Swift, `:architecture` for Kotlin.
- 100% statement coverage for `api`, `core`, `adapter`, and `bind`.
- Gradle dependency verification with SHA-256 for every artifact.
- `scripts/guardrail-check.sh` and `.github/workflows/guardrails.yml` raise
  an alarm when a pull request changes a guardrail or adds a bypass. The
  check passes only with Brian's `guardrail-approved` label. CODEOWNERS
  requests his review on the same paths.

## Consequences

- Weakening a check is always visible and approved.
- A rule that does not fit gets a scoped exclusion in its tool's config,
  with a comment, where the audit sees it.
- Branch protection must require the CI jobs, `Guardrail audit`, and code
  owner review for the alarm to be a hard gate.
