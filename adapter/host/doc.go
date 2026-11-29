// Package host is the adapter between the platform bindings and the core.
//
// It composes the core recorder with this platform's drivers (SQLite
// index, file spool, HTTPS uploader, WAV encoder) and flattens the result
// into an API that gomobile can bind: strings, byte slices, ints, bools,
// errors, and small interfaces. Structured values cross as JSON. The
// binding packages under bind/ wrap Engine one-to-one and add OS-specific
// names; a future Linux or macOS app calls Engine directly or through its
// own binding.
//
// Host and Transcriber are implemented by the platform bridge. Engine runs
// its upload, transcription, and retention jobs in the background until
// Close. Every Engine method is safe for concurrent use.
package host
