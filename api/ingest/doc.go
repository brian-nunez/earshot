// Package ingest defines the wire contract for uploading audio chunks from a
// device to the earshot server.
//
// A device sends PUT /v1/chunks/<chunk-id> with the encoded audio as the
// body and the metadata in X-Earshot-* headers. The server validates the
// metadata with [Parse], checks the body against the declared SHA-256,
// stores it, and answers with an [Ack]. Uploads are idempotent by chunk ID,
// so a device retries until it receives an Ack.
//
// The package imports only the standard library and [chunkid], and no
// network or I/O packages: headers cross through [HeaderReader] and
// [HeaderWriter], which http.Header implements. The core depends on this
// package, so it must stay free of I/O. Every type is a value and safe for
// concurrent use.
package ingest
