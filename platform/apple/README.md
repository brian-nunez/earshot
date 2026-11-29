# Earshot Apple bridge

This Swift package connects Apple apps to the Go engine. Apps use the
`EarshotBridge` protocols and value types. One target, `EarshotGoBinding`,
talks to the framework that gomobile generates.

```text
App -> EarshotBridge -> EarshotGoBinding -> Earshot.xcframework -> bind/ios -> adapter/host -> core
```

## Targets

| Target | Platforms | Purpose |
| --- | --- | --- |
| `EarshotBridge` | iOS, macOS, Linux | Protocols, Codable values, JSON contracts, and relays. It imports only Foundation, Dispatch, and Synchronization. |
| `EarshotGoBinding` | iOS, macOS | `GoRecorderEngine`, the only code that imports the generated `Earshot` module. The import is internal, so no generated type leaves the target. |
| `Earshot` | iOS, macOS | The gomobile binary target at `Frameworks/Earshot.xcframework`. The build creates it and git ignores it. |

The package targets iOS 26 and macOS 26. It builds in Swift 6 language mode
with complete concurrency checking. Warnings are errors.

## Using the bridge

App code depends on `RecorderEngine`, `EngineEventSink`, and
`PlatformTranscriber`. The composition root creates the engine once.

```swift
import EarshotBridge
import EarshotGoBinding

let engine: any RecorderEngine = try GoRecorderEngine(
  config: config,
  sink: eventSink,
  transcriber: speechTranscriber,
  transcriptionTimeout: .seconds(120)
)
```

`RecorderEngine` methods block until Go returns. Call them from a background
task or an audio queue. `push(pcm:)` takes interleaved signed 16-bit
little-endian PCM, and `PCMEncoding.interleavedLittleEndian(_:)` builds it.

Go calls `EngineEventSink.receive(_:)` on its own thread. A sink returns
quickly and never calls the engine synchronously.

Go calls the transcriber from a blocking callback. `BlockingTranscriber`
runs the async `transcribe(wavURL:)` in a detached task and waits for it. A
call on the main thread throws `BridgeError.blockingCallOnMainThread`. A
timeout cancels the task and throws `BridgeError.timedOut`. The engine's
transcription timeout defaults to 120 seconds, so a stuck transcriber cannot
block `close()` forever.

`close()` releases the sink and the transcriber even when Go keeps its
adapters alive. A sink that retains its owner frees it at that point.

The JSON that crosses the binding lives in `contract/wire` at the repository
root. `JSONContractTests` reads those files, and so do the Go and Kotlin
tests.

## Building the framework

The framework builds on macOS with Xcode.

```shell
make -C platform/apple xcframework
```

This runs `gomobile bind -target=ios,iossimulator,macos` on `./bind/ios`.
On macOS, `make test` stops with a message when the framework is missing.

## Checks

```shell
make -C platform/apple check
```

`check` runs these targets.

| Target | Command |
| --- | --- |
| `format-check` | `swift format lint --strict` with the root `.swift-format` |
| `lint` | `swiftlint lint --strict` with the root `.swiftlint.yml` |
| `test` | `swift test`, including `ArchitectureTests` |

`make format` rewrites files in place. `make bind-check` rebuilds the
framework and runs `check` on macOS. It reports a skip on Linux.

Every tool runs through `scripts/tools.sh`. On Linux, Swift runs in the
`swift:6.3.3-noble` container with the repository mounted. SwiftLint runs
its dynamic binary in the same container, which provides SourceKit, so the
custom rules in `.swiftlint.yml` run on every platform. `ArchitectureTests`
enforces the same rules as a second check. `swift format` reads the root
`.swift-format` through `--configuration`.

## Architecture tests

`Tests/ArchitectureTests` scans the package sources and fails when:

- a file outside `Sources/EarshotGoBinding` imports `Earshot`
- `EarshotGoBinding` imports `Earshot` with public or package access
- a target imports a module outside its allowlist
- any file contains a lint, format, or test bypass marker
- library code prints, logs, crashes on purpose, or uses `try!` or `as!`
- `EarshotBridge` uses `@unchecked Sendable` or `nonisolated(unsafe)`
- library code looks up a class by name with `NSClassFromString`
- a nested `.swift-format`, `.swiftlint.yml`, `.editorconfig`, `lint.xml`,
  or lint baseline file exists in the package

Fix the code when a rule fails. A new target needs an entry in the import
allowlist in `ImportBoundaryTests.swift`.
