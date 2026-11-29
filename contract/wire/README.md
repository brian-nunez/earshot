# Wire contract fixtures

These files are the JSON that crosses the Go binding. Go, Swift, and Kotlin
tests all read them, so a field renamed or added on one side fails the
other two.

| File | Producer | Consumer |
| --- | --- | --- |
| `config.json` | Swift and Kotlin bridges | Go `adapter/host` (rejects unknown fields) |
| `events.json` | Go `adapter/host` | Swift and Kotlin event sinks |
| `search_hits.json` | Go `adapter/host` | Swift and Kotlin search results |
| `transcriber_result.json` | Swift and Kotlin platform transcribers | Go `driver/transcribe/platform` |

Change a fixture only together with the code on both sides of the boundary.
