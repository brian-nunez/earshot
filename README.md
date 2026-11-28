# earshot

earshot records audio in the background on a phone, even with the screen
locked. It stores the audio in 30-second chunks, keeps a rolling 30 minutes
on the device, and uploads each chunk to an earshot server. The server keeps
the raw audio in an S3-compatible bucket and transcribes it. With data
sharing off, nothing leaves the phone and the phone transcribes the audio
itself.

Most of earshot is Go. iOS and Android reach it through gomobile. Swift and
Kotlin hold only the platform bridges.

## Layout

| Path | What it holds |
| --- | --- |
| `api/` | The chunk ID format and upload wire contract shared by devices and the server |
| `core/` | Chunking, retention, transcription planning, and the recorder, behind ports |
| `driver/` | SQLite index, file spool, HTTPS uploader, and the platform transcriber adapter |
| `native/` | Go packages that use cgo, such as a future on-device Whisper |
| `adapter/host` | The core composed with its drivers, as a bindable API |
| `bind/ios`, `bind/android` | gomobile entry packages, one per OS |
| `platform/apple` | Swift bridge package |
| `platform/android` | Kotlin bridge modules |
| `server/` | Ingest API, Postgres store, S3 storage, and the transcription worker |
| `internal/archtest` | Architecture tests for the Go layers |

[AGENTS.md](AGENTS.md) describes the layer rules.
[docs/adr](docs/adr/README.md) records the decisions behind them.

## Requirements

- Go 1.21 or newer. `go.mod` selects the pinned toolchain.
- Docker, for Swift on Linux and for integration tests.
- JDK 21, for Android.
- macOS with Xcode, to build the iOS framework.

`make tools` installs the pinned Go tools. The Android SDK, NDK, and
SwiftLint install on first use. Everything lands in `.tools/`.

## Use

```shell
make doctor            # check the toolchain
make check             # every pull request check
make android-aar       # build the Android library
make apple-bind-check  # build the iOS framework and test the Swift bridge (macOS)
```

The server reads `DATABASE_URL`, `EARSHOT_AUTH_TOKENS`, and S3 credentials
from the environment:

```shell
go run ./server/cmd/earshot-server -help
```

## Privacy

A chunk captured with data sharing off never reaches the uploader. A chunk
captured with sharing on stays on the phone until the server acknowledges
it, then for the rest of the 30-minute window. Recording other people can
require their consent where you live.
