// Package chunkid defines the session and chunk identifiers shared by the
// device and the server.
//
// A session ID is a ULID: it encodes the session's start time, so IDs sort
// chronologically. A chunk ID is a session ID followed by the chunk's
// zero-padded sequence number. Both sides parse IDs with the same rules, so
// an ID that one side accepts the other side accepts too.
//
// The package is a leaf: it imports only the standard library. Every type is
// a value and safe for concurrent use.
package chunkid
