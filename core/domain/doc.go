// Package domain holds the value types every core package shares: audio
// formats, sessions, chunks, transcription engines, transcripts, and
// events, plus the sentinel errors drivers return.
//
// Engines carry a priority. A lower value wins when a chunk has several
// transcripts: device Whisper, then the platform recognizer, then server
// engines, as the Priority* bands define.
//
// The package is a leaf of the core: it imports only the standard library
// and the api packages. Every type is a plain value and safe to copy.
package domain
