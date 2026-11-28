// Package store records earshot server state in Postgres: devices, uploaded
// chunks, transcription engines, transcripts with their segments, and the
// transcription job queue.
//
// A [Store] wraps an *rdb.DB opened with the bkit Postgres driver. The
// schema ships as embedded migrations that [Store.Migrate] applies. Raw
// audio is not stored here: a chunk row records the bucket and object key
// that hold it.
//
// Chunks are written once. [Store.RecordChunk] is idempotent per chunk ID
// and reports [ErrConflict] when the same ID arrives with different
// content. Recording a chunk enqueues one job for every enabled server
// engine in the same transaction.
//
// Jobs move from pending to running when a worker claims them with
// [Store.ClaimJobs], which locks rows with FOR UPDATE SKIP LOCKED so
// workers never claim the same job twice. A claim holds a lease. A worker
// finishes a job with [Store.CompleteJob], [Store.RetryJob], or
// [Store.FailJob], each of which reports [ErrLeaseLost] when the lease
// passed to another worker. An expired lease makes the job claimable again.
//
// Timestamps that order work, such as lease expiry and retry times, come
// from the database clock so that every server instance agrees on them.
//
// Callers open and close the *rdb.DB, run [Store.Migrate] before other
// calls, and supply validated values: the store trusts chunk IDs, engine
// IDs, and codecs it receives. A Store is safe for concurrent use. Its zero
// value is not usable; create one with [New].
package store
