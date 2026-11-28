// Package httpupload implements port.Uploader over HTTPS against the
// earshot server's ingest API.
//
// Upload sends one chunk as PUT /v1/chunks/<chunk-id> with the metadata
// headers from api/ingest and a bearer token, and succeeds only when the
// server acks that exact chunk. Any other response is an error, so the
// recorder keeps the chunk and retries. Plain http is accepted only for
// loopback and emulator hosts.
//
// An Uploader is safe for concurrent use.
package httpupload
