package transcribe

import (
	"context"
	"errors"
	"fmt"

	wire "github.com/brian-nunez/earshot/api/ingest"
)

// Priority band for server engines. It mirrors the server band of the
// device-side engine registry: device engines rank below 300, so their
// transcripts win over server ones.
const (
	// PriorityServer is the lowest priority a server engine may use.
	PriorityServer = 300
	// PriorityServerMax is the highest priority a server engine may use.
	PriorityServerMax = 399
)

// maxEngineIDLen bounds an engine ID.
const maxEngineIDLen = 64

// Sentinel errors. Match them with errors.Is.
var (
	// ErrPermanent marks an engine failure that retrying cannot fix, such as
	// audio the engine cannot decode or a model it does not have. Engines
	// wrap it; the Worker then fails the job without retrying.
	ErrPermanent = errors.New("transcribe: permanent failure")
	// ErrInvalidEngine reports an engine that cannot be registered.
	ErrInvalidEngine = errors.New("transcribe: invalid engine")
	// ErrUnknownEngine reports an engine ID that is not registered.
	ErrUnknownEngine = errors.New("transcribe: unknown engine")
	// ErrInvalidConfig reports a Worker built from unusable settings.
	ErrInvalidConfig = errors.New("transcribe: invalid config")
)

// Request is one chunk to transcribe.
type Request struct {
	// ChunkID identifies the chunk, for engines that log or cache.
	ChunkID string
	// Codec is the encoding of Audio.
	Codec wire.Codec
	// Model selects the engine's model. Empty means the engine's default.
	Model string
	// Audio holds the chunk's encoded audio, at most
	// ingest.MaxChunkBytes long.
	Audio []byte
}

// Segment is a timed span of transcript text. Offsets are relative to the
// chunk start.
type Segment struct {
	StartMs    int64
	EndMs      int64
	Text       string
	Confidence float64
	// Speaker labels the voice, or is empty when the engine does not
	// separate speakers.
	Speaker string
}

// Transcript is an engine's output for one chunk.
type Transcript struct {
	// Language is the detected or configured language tag, such as "en".
	Language   string
	Text       string
	Confidence float64
	Segments   []Segment
}

// Engine transcribes chunk audio on the server. Implementations must be
// safe for concurrent use.
type Engine interface {
	// ID names the engine, such as "server.whisper". It is stable across
	// versions: lowercase letters, digits, '.', '_', and '-', at most 64
	// bytes.
	ID() string
	// Version identifies the engine build or release. A new version stores
	// its transcripts beside the old ones.
	Version() string
	// Priority ranks the engine's transcripts, between PriorityServer and
	// PriorityServerMax. A lower value wins.
	Priority() int
	// Transcribe returns the transcript of req. It honors ctx, and wraps
	// ErrPermanent in failures that retrying cannot fix.
	Transcribe(ctx context.Context, req Request) (Transcript, error)
}

// validateEngine checks e's ID, version, and priority.
func validateEngine(e Engine) error {
	id := e.ID()
	if id == "" || len(id) > maxEngineIDLen {
		return fmt.Errorf("%w: id %q must be 1 to %d bytes", ErrInvalidEngine, id, maxEngineIDLen)
	}
	for i := range len(id) {
		c := id[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '.' && c != '_' && c != '-' {
			return fmt.Errorf("%w: id %q has character %q", ErrInvalidEngine, id, c)
		}
	}
	if e.Version() == "" {
		return fmt.Errorf("%w: %q has no version", ErrInvalidEngine, id)
	}
	if p := e.Priority(); p < PriorityServer || p > PriorityServerMax {
		return fmt.Errorf("%w: %q priority %d is outside %d to %d", ErrInvalidEngine, id, p, PriorityServer, PriorityServerMax)
	}
	return nil
}
