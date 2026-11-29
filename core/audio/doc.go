// Package audio holds pure-Go audio encoders that implement port.Encoder.
//
// WAV writes canonical RIFF/WAVE files around 16-bit PCM. Device
// transcribers read WAV, and it is the stored encoding until a compressed
// encoder from native/ replaces it. Encoders are stateless and safe for
// concurrent use.
package audio
