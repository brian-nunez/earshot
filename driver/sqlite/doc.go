// Package sqlite implements port.Index on SQLite through bkit rdb and its
// pure-Go SQLite driver, so the device index needs no cgo.
//
// Open applies the embedded migrations, which define sessions, chunks,
// upload jobs, transcription engines, and transcripts. A chunk can hold
// many transcripts, one per engine, engine version, and model. Search reads
// a full-text index over transcript segments and returns matches from each
// chunk's preferred transcript, the one whose engine has the lowest
// priority.
//
// Missing rows return errors matching domain.ErrNotFound. Constraint
// violations return the rdb sentinels. An Index is safe for concurrent use;
// call Close when done.
package sqlite
