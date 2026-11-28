# 0001. Layered architecture with per-OS bindings and native bridges

- Status: Accepted
- Date: 2026-11-28
- Deciders: Brian Nunez

## Context

earshot runs on iOS and Android first, and later on macOS and Linux. Most
logic should be written once in Go. Each OS still owns audio capture,
background execution, speech recognition, and the UI. gomobile can bind Go
to Swift and Kotlin, but its generated types are awkward and limited to
simple types.

## Decision

The code is split into layers with dependencies pointing inward:

1. `core` holds domain logic behind ports. It imports only the standard
   library and `api`.
2. `driver` and `native` implement ports. Only `native` may use cgo.
3. `adapter/host` composes the core with drivers and flattens it into a
   bindable API that uses strings, bytes, numbers, errors, and small
   interfaces, with JSON for structured values.
4. `bind/<os>` is one gomobile entry package per OS. Each wraps
   `adapter/host` one-to-one and adds OS-specific names, such as audio
   session interruptions on iOS and audio focus on Android.
5. The native bridge in each language wraps the generated code behind its
   own protocols. One Swift target and one Gradle module touch generated
   types. App code depends only on the bridge protocols.

A Linux app calls `adapter/host` from Go with no binding. macOS adds
`bind/macos` and shares the Swift bridge with iOS.

## Consequences

- The core is testable with in-memory fakes and stays at 100% coverage.
- Replacing gomobile, or changing a generated signature, touches one Go
  package and one bridge file per language.
- The binding surface is locked by golden files and checked for gomobile
  compatibility in `go test`, before a native build.
- Every crossing has two translations, Go to flat Go and flat Go to native.
  That costs some code and a JSON encode per event, which is small next to
  audio I/O.
