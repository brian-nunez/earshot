// Package ingest serves the chunk upload endpoint that devices call:
// PUT /v1/chunks/<chunk-id>, as the api/ingest wire contract defines.
//
// A [Handler] authenticates the request through an [Authenticator],
// validates the chunk metadata with ingest.Parse, reads at most
// ingest.MaxChunkBytes of body, and verifies its SHA-256. It then writes the
// audio to an objex.Bucket under chunks/<device>/<session>/<chunk-id>.<codec>
// and records the chunk through a [Store], which also enqueues
// transcription. The handler answers with an ingest.Ack only after both
// writes succeed, because a device deletes its copy once it sees the ack.
//
// Uploads are idempotent. Uploading a stored chunk again with the same
// SHA-256 answers with Ack.Duplicate set and writes nothing. The same chunk
// ID with different content answers 409 Conflict and leaves the stored
// chunk unchanged. Objects are written with an if-not-exists condition, so
// concurrent uploads of one chunk never overwrite each other.
//
// Errors answer with a JSON body {"error": "..."}: 404 for a path outside
// the endpoint, 405 for a method other than PUT, 401 for failed
// authentication, 400 for invalid metadata or a body that does not match
// its SHA-256, 413 for an oversized body, 409 for conflicting content, and
// 500 when storage fails.
//
// [StaticTokens] is an [Authenticator] that accepts bearer tokens from
// configuration. Callers mount the Handler at ingest.PathChunks, wrap it in
// an http.Server with timeouts, and run the store's migrations first. A
// Handler and StaticTokens are safe for concurrent use.
package ingest
