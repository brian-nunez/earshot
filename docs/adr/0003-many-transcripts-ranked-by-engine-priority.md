# 0003. Many transcripts per chunk, ranked by engine priority

- Status: Accepted
- Date: 2026-11-28
- Deciders: Brian Nunez

## Context

Transcription engines will change. The server transcribes by default.
Devices transcribe only when data sharing is off. Whisper may run on the
device later. Re-running a better model must not destroy earlier results.

## Decision

- A chunk holds any number of transcripts, unique by engine, engine
  version, and model, on the device and on the server.
- Engines are rows with a location and a priority. Lower wins: device
  Whisper (100s), then the platform recognizer (200s), then server engines
  (300s). The preferred transcript is the done transcript with the best
  engine, then the newest.
- A pending transcript row is the job. The server claims jobs with
  `FOR UPDATE SKIP LOCKED` and re-transcribes asynchronously by enqueueing
  jobs for an engine and model.
- Every engine implements one port and passes
  `driver/transcribe/transcribetest`. Device Whisper will be a `native/`
  package behind a build tag. It is not bundled today.

## Consequences

- Adding or swapping an engine is a new package and an engine row, with no
  schema change.
- Storage grows with each re-transcription. A later retention rule can
  prune superseded transcripts.
