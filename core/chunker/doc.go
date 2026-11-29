// Package chunker splits a continuous PCM stream into fixed-duration
// chunks without gaps or overlap: concatenating every chunk Push returns,
// followed by Flush, reproduces the input up to a trailing partial frame.
//
// A Chunker is not safe for concurrent use; the recorder owns one per
// session.
package chunker
