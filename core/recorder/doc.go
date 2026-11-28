// Package recorder is the core of earshot: it turns a live PCM stream into
// stored chunks and runs the jobs that upload, transcribe, and expire them.
//
// A Recorder owns the active session. Push splits incoming PCM into
// fixed-duration chunks, encodes each one, writes it to the spool, and
// records it in the index with an upload job when data sharing is on, or a
// device transcription job when it is off. SyncOnce, TranscribeOnce, and
// SweepOnce each run one batch of background work, and Tick runs one
// non-overlapping round of all three. The adapter schedules Tick on an
// interval.
//
// Guarantees:
//   - A chunk holding any audio captured with sharing off is never passed
//     to the uploader.
//   - A chunk is deleted only when the retention policy allows it, so an
//     unacknowledged chunk survives any outage.
//   - Chunks of a session are gapless: their PCM concatenates to the input.
//
// The Recorder reaches the outside world only through the ports in Deps,
// which the adapter layer supplies. All methods are safe for concurrent use.
package recorder
