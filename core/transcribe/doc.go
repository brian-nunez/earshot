// Package transcribe chooses which transcription engines run on the device
// and how engines rank against each other.
//
// Engines rank by priority, lowest first: device Whisper, then the platform
// recognizer, then server engines. The same order picks the preferred
// transcript when a chunk has several. The functions are pure and safe for
// concurrent use.
package transcribe
