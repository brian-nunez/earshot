# earshot agent guide

earshot records audio in the background on a phone, stores it in 30-second
chunks, and uploads them to a server that keeps the raw audio in an
S3-compatible bucket and transcribes it. Most of the code is Go. Swift and
Kotlin hold only the platform bridges.

## Layers

```text
platform (Swift/Kotlin app, later)   talks only to the native bridge
native bridge (Swift, Kotlin)        platform/apple, platform/android
bind/<os> (Go, gomobile entry)       wraps adapter/host one-to-one
adapter/host (Go)                    composes core + drivers, flat API
core (Go, pure)                      domain logic behind ports
driver/ (Go)                         pure-Go implementations of ports
native/ (Go, cgo)                    the only packages that may use cgo
api/ (Go)                            wire contract shared with the server
server/ (Go)                         ingest, storage, transcription
```

Dependencies point inward. `internal/archtest/boundary_test.go` and the
depguard rules in `.golangci.yml` enforce the Go graph. The Swift and Kotlin
graphs are enforced by `platform/apple/Tests/ArchitectureTests` and
`platform/android/architecture`. A new package needs a layer entry first.
A new OS (macOS, Linux) adds a `bind/<os>` package or calls `adapter/host`
directly, and never changes the core. See
[ADR 0001](docs/adr/0001-layered-architecture-with-bindings-and-bridges.md).

## Rules

- **Standard library first.** A new direct dependency in Go, Swift, or
  Kotlin needs Brian's approval.
- **Core purity.** The core imports only the standard library and `api/`. It
  reads time through `port.Clock`, files through `port.Spool`, and the
  network through `port.Uploader`.
- **cgo only in `native/`.** Nothing else imports `"C"`.
- **Binding surface.** `bind/*` exports only types gomobile can bind.
  `internal/archtest/testdata/bind_*.golden` locks the surface. Update it
  with `go test ./internal/archtest -update` and review the diff with the
  Swift and Kotlin bridges.
- **Privacy.** A chunk captured with sharing off never reaches the uploader.
  A chunk is deleted only when `core/retention` allows it, so an unacked
  chunk survives any outage.
- **Transcripts.** A chunk holds many transcripts, one per engine, version,
  and model. Engines rank by priority: device Whisper, then the platform
  recognizer, then server engines. A new engine passes
  `driver/transcribe/transcribetest`. See
  [ADR 0003](docs/adr/0003-many-transcripts-ranked-by-engine-priority.md).
- **Dependency patches** live in `patches/<module>/v<version>` with a
  checksum manifest, and apply only in the disposable tree that
  `scripts/patched-tree.sh` builds. `go.mod` never points at a fork. The
  libc patch keeps SQLite alive under Android's x86_64 seccomp filter. See
  [ADR 0004](docs/adr/0004-patch-libc-syscalls-in-a-build-tree.md).
- **Errors** are sentinel values matched with `errors.Is`. No panics for
  control flow.
- **Lint is strict and suppression-free** in every language. `make
  no-bypass` fails on `//nolint`, `//lint:ignore`, `#nosec`, `t.Skip`,
  `swiftlint:disable`, `XCTSkip`, `@Suppress`, `ktlint-disable`, `@Ignore`,
  and similar markers. Fix the finding. A rule that truly does not apply
  gets a scoped, commented exclusion in the tool's config.
- **Coverage.** `api`, `core`, `adapter`, and `bind` keep 100% statement
  coverage without external services. Delete unreachable branches instead of
  testing around them.
- **Docs.** Every Go package has a `doc.go`. Every exported identifier has
  godoc. Public Swift and Kotlin declarations have doc comments.
- **Prose** in READMEs and docs uses short declarative sentences. No em
  dashes and no semicolons.

## Tooling

Every version is pinned once in `make/development.mk` (Go, golangci-lint,
govulncheck, deadcode, gremlins, Swift, SwiftLint, JDK, Android SDK, NDK,
Postgres) or in `platform/android/gradle/libs.versions.toml` (Gradle
plugins and libraries, with SHA-256 dependency verification). gomobile is
pinned by the `tool` directives in `go.mod`. `scripts/tools.sh` installs and
runs every tool from `.tools/`. Make and CI use only that script.

## Validation

```shell
make doctor
make check
```

`make check` runs the Go checks (`go-check`: script tests, no-bypass,
format, lint, vet with every tag, vet for every OS and word size, tidy,
build with and without cgo, race tests with the coverage gate, deadcode,
govulncheck), then `apple-check` and `android-check`. `make
test-integration` (Docker), `make test-fuzz`, `make test-mutation`, `make
android-emulator-smoke`, and `make apple-bind-check` (macOS) run nightly.

## Commits

Every commit follows Conventional Commits 1.0.0, checked by commitlint.
Scopes are package areas: `core`, `adapter`, `bind`, `driver`, `server`,
`api`, `apple`, `android`, or `ci`, `build`, `docs`, `chore` for
repository-wide changes. Summaries are imperative, lowercase, and 72
characters or fewer. Bodies state why, what, and impact.

## Boundaries

- `.tools/`, `coverage*.out`, `platform/*/build`, `.build`, and generated
  gomobile artifacts are build output. Never commit them.
- Guardrails are protected by `.github/workflows/guardrails.yml` and
  CODEOWNERS ([ADR 0002](docs/adr/0002-enforce-guardrails-deterministically.md)).
  Never loosen a check to make CI pass. A deliberate guardrail change says
  why in the pull request and waits for Brian's `guardrail-approved` label.
- Pull requests are merged by Brian.
