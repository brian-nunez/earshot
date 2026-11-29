# earshot Android bridge

This Gradle project connects Android apps to the earshot Go engine. Apps call
the Kotlin interfaces in `:bridge-api`. The `:bridge` module implements them
over the gomobile library built from `bind/android`.

## Modules

| Module | Purpose |
| --- | --- |
| `:bridge-api` | Pure Kotlin interfaces and data classes for app code. It has no Android or JSON dependencies. |
| `:bridge` | Android library that implements `RecorderEngine` over the generated library. It is the only module that depends on `libs/earshot.aar`. |
| `:architecture` | Test-only module. `ImportBoundaryTest` scans every module and fails on boundary or bypass violations. |

## Usage

```kotlin
val engine: RecorderEngine = EarshotBridge.create(config) { event -> handle(event) }
engine.registerTranscriber(myTranscriber)
engine.start()
engine.pushPcm(pcmBytes)
val hits = engine.search("coffee", limit = 10)
engine.stop()
engine.close()
```

PCM is interleaved signed 16-bit little-endian at the configured sample rate
and channel count. Engine failures throw `EngineException`. The Go engine
validates the configuration, the same as for the Swift bridge. The event sink
runs on the engine thread and must return quickly. An exception or error the
sink throws drops that event and never reaches the Go thread.

Each transcription is cancelled after `transcriptionTimeout`, which defaults
to `EarshotBridge.DEFAULT_TRANSCRIPTION_TIMEOUT` (120 seconds), so a stuck
transcriber cannot block `close()` forever. Pass a different value with
`EarshotBridge.create(config, transcriptionTimeout = 30.seconds) { ... }`.
`close()` releases the sink and every registered transcriber, even when Go
keeps its adapters alive.

The JSON that crosses the binding lives in `contract/wire` at the repository
root. `ContractFixturesTest` reads those files, and so do the Go and Swift
tests.

## Requirements

JDK 21 must be on `PATH`. `make` installs the pinned Android SDK and NDK into
`.tools/` at the repository root through `scripts/tools.sh`. Go builds the
generated library.

## Commands

```shell
make -C platform/android aar      # rebuild bridge/libs/earshot.aar from bind/android
make -C platform/android format   # apply ktlint formatting
make -C platform/android lint     # ktlint, detekt, and Android Lint
make -C platform/android test     # unit tests for :bridge-api and :bridge
make -C platform/android check    # lint, unit tests, and architecture tests
```

Every target builds the generated library first when it is missing or older
than any Go source under `bind/`, `adapter/`, `core/`, `driver/`, `api/`,
`patches/`, `go.mod`, or `go.sum`. Pass
`GRADLE_FLAGS=--offline` to build from the local Gradle cache.

## Guardrails

The Gradle wrapper checks the distribution against a pinned SHA-256.
`gradle/verification-metadata.xml` pins a SHA-256 for every dependency, so an
unlisted or altered artifact fails the build. Run `make verification-metadata`
after changing a version in `gradle/libs.versions.toml` and review the diff.

ktlint, detekt, Android Lint, and the Kotlin compiler all treat warnings as
errors. None of them has a baseline. `ImportBoundaryTest` rejects suppression
annotations, skipped tests, `println`, and the `!!` operator in any module.
It also fails when:

- code outside `bridge/src/main` uses the generated package or the gomobile
  runtime package `go`
- a file that references the generated package declares a public symbol
- any module looks up a class by name with `Class.forName`
- a nested `.editorconfig`, `lint.xml`, lint baseline, `.swift-format`, or
  `.swiftlint.yml` exists below `platform/android`
