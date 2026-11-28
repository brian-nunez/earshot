// Package platform adapts a speech recognizer implemented by the platform
// bridge (Swift or Kotlin) to port.Transcriber.
//
// The bridge implements Platform, which takes a WAV file path and returns
// the transcript as JSON. Transcriber writes each chunk's WAV to a private
// temporary directory, calls the platform, validates the result, and
// removes the file. Platform engines rank in the platform priority band,
// after device Whisper and before server engines.
//
// A Transcriber is safe for concurrent use when its Platform is.
package platform
