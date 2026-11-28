// Package transcribetest is the conformance suite every port.Transcriber
// must pass: platform recognizers, device Whisper, and any future engine.
//
// An engine's tests call Run with a constructor. The suite checks the
// engine's identity and priority band, that transcripts name their chunk
// and engine, that segments are ordered and inside the chunk, and that a
// canceled context fails. Passing the suite is what makes an engine
// swappable.
package transcribetest
