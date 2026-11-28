package port

import (
	"context"
	"time"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/domain"
)

// Clock supplies the current time.
type Clock interface {
	Now() time.Time
}

// Encoder turns one chunk of PCM into its stored encoding.
type Encoder interface {
	// Codec names the encoding Encode produces.
	Codec() ingest.Codec
	// Encode encodes pcm, which holds whole frames of f.
	Encode(pcm []byte, f domain.Format) ([]byte, error)
}

// Spool stores chunk files by name.
type Spool interface {
	Write(name string, data []byte) error
	// Read returns an error matching domain.ErrNotFound for a missing file.
	Read(name string) ([]byte, error)
	// Remove deletes a file. Removing a missing file succeeds.
	Remove(name string) error
}

// Index records sessions, chunks, upload jobs, and transcripts.
type Index interface {
	CreateSession(ctx context.Context, s domain.Session) error
	EndSession(ctx context.Context, id chunkid.SessionID, endedAtMs int64) error

	// AddChunk records c, an upload job when c.Sharing is set, and a
	// pending transcript for each engine in transcribe.
	AddChunk(ctx context.Context, c domain.Chunk, transcribe []domain.EngineID) error

	// DueUploads returns up to limit upload jobs whose next attempt is at
	// or before nowMs, oldest chunk first.
	DueUploads(ctx context.Context, nowMs int64, limit int) ([]domain.UploadJob, error)
	// MarkUploaded records the server's ack and drops the upload job.
	MarkUploaded(ctx context.Context, id chunkid.ID, ackedAtMs int64) error
	// DeferUpload records a failed attempt and when to try again.
	DeferUpload(ctx context.Context, id chunkid.ID, nextAttemptMs int64, reason string) error

	// RetentionCandidates returns up to limit chunks whose audio ended at
	// or before cutoffMs, oldest first.
	RetentionCandidates(ctx context.Context, cutoffMs int64, limit int) ([]domain.Chunk, error)
	// DeleteChunk removes a chunk with its jobs and transcripts.
	DeleteChunk(ctx context.Context, id chunkid.ID) error

	// RegisterEngine records or updates an engine and its priority.
	RegisterEngine(ctx context.Context, e domain.Engine) error
	// PendingTranscripts returns up to limit transcript jobs due at nowMs.
	PendingTranscripts(ctx context.Context, nowMs int64, limit int) ([]domain.TranscriptJob, error)
	// SaveTranscript completes the pending job for t.ChunkID and t.Engine.
	SaveTranscript(ctx context.Context, t domain.Transcript, completedAtMs int64) error
	// DeferTranscript records a failed attempt and when to try again.
	DeferTranscript(ctx context.Context, id chunkid.ID, engine domain.EngineID, nextAttemptMs int64, reason string) error

	// Search returns up to limit segments matching query from each chunk's
	// preferred transcript.
	Search(ctx context.Context, query string, limit int) ([]domain.Hit, error)
}

// Uploader sends one chunk to the server and returns once it is acked.
type Uploader interface {
	Upload(ctx context.Context, deviceID string, c domain.Chunk, audio []byte) error
}

// Transcriber turns one chunk's WAV audio into a transcript.
type Transcriber interface {
	Engine() domain.Engine
	Transcribe(ctx context.Context, c domain.Chunk, wav []byte) (domain.Transcript, error)
}

// Events receives core events for the platform. Emit must not block.
type Events interface {
	Emit(e domain.Event)
}
