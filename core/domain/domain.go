package domain

import (
	"errors"
	"fmt"
	"time"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
)

// Sentinel errors shared by the core and the drivers that implement its
// ports.
var (
	// ErrNotFound reports a missing session, chunk, or transcript.
	ErrNotFound = errors.New("earshot: not found")
	// ErrInvalidFormat reports an unsupported PCM format.
	ErrInvalidFormat = errors.New("earshot: invalid audio format")
	// ErrNotRecording reports a call that needs an active session.
	ErrNotRecording = errors.New("earshot: not recording")
	// ErrAlreadyRecording reports Start while a session is active.
	ErrAlreadyRecording = errors.New("earshot: already recording")
	// ErrUnknownEngine reports a transcript job for an engine that is not
	// registered.
	ErrUnknownEngine = errors.New("earshot: unknown transcription engine")
)

// bytesPerSample is the width of one 16-bit PCM sample.
const bytesPerSample = 2

// Format describes interleaved signed 16-bit little-endian PCM.
type Format struct {
	SampleRate int
	Channels   int
}

// Validate reports whether the format is one the core records.
func (f Format) Validate() error {
	if f.SampleRate < 8000 || f.SampleRate > 48000 || f.Channels < 1 || f.Channels > 2 {
		return fmt.Errorf("%w: %d Hz, %d channels", ErrInvalidFormat, f.SampleRate, f.Channels)
	}
	return nil
}

// FrameBytes is the size of one sample across every channel.
func (f Format) FrameBytes() int {
	return f.Channels * bytesPerSample
}

// BytesFor returns the PCM size of d, rounded down to whole frames.
func (f Format) BytesFor(d time.Duration) int {
	return int(int64(f.SampleRate)*d.Milliseconds()/1000) * f.FrameBytes()
}

// DurationMs returns the playback length of n PCM bytes.
func (f Format) DurationMs(n int) int64 {
	return int64(n/f.FrameBytes()) * 1000 / int64(f.SampleRate)
}

// Session is one continuous recording.
type Session struct {
	ID          chunkid.SessionID
	DeviceID    string
	StartedAtMs int64
	Format      Format
	Codec       ingest.Codec
}

// ChunkState is a chunk's position in the upload lifecycle.
type ChunkState string

// Chunk states.
const (
	// StateRecorded means the chunk is on disk and not confirmed by the server.
	StateRecorded ChunkState = "recorded"
	// StateAcked means the server confirmed it stored the chunk.
	StateAcked ChunkState = "acked"
)

// Chunk is one encoded slice of a session.
type Chunk struct {
	ID          chunkid.ID
	StartedAtMs int64
	DurationMs  int64
	Size        int64
	SHA256      [32]byte
	Codec       ingest.Codec
	// Sharing records the data-sharing setting at capture time. A chunk
	// captured with sharing off never leaves the device.
	Sharing   bool
	State     ChunkState
	AckedAtMs int64
}

// EndedAtMs is when the chunk's audio ends.
func (c Chunk) EndedAtMs() int64 {
	return c.StartedAtMs + c.DurationMs
}

// AudioName is the spool file name of the chunk's encoded audio.
func (c Chunk) AudioName() string {
	return c.ID.String() + "." + string(c.Codec)
}

// TranscriptionName is the spool file name of the WAV audio that device
// transcribers read. It equals AudioName when the chunk is already WAV.
func (c Chunk) TranscriptionName() string {
	if c.Codec == ingest.CodecWAV {
		return c.AudioName()
	}
	return c.ID.String() + ".transcribe.wav"
}

// UploadJob is a chunk waiting for upload.
type UploadJob struct {
	Chunk    Chunk
	Attempts int
}

// Location is where a transcription engine runs.
type Location string

// Engine locations.
const (
	LocationDevice Location = "device"
	LocationServer Location = "server"
)

// EngineID names a transcription engine, such as "device.whisper" or
// "device.apple.speech".
type EngineID string

// Priority bands. A lower priority wins when several transcripts exist for
// one chunk. Engines in a band may use any value inside it.
const (
	// PriorityDeviceWhisper is the band for Whisper running on the device.
	PriorityDeviceWhisper = 100
	// PriorityDevicePlatform is the band for the OS speech recognizer.
	PriorityDevicePlatform = 200
	// PriorityServer is the band for server-side engines.
	PriorityServer = 300
)

// Engine describes a transcription engine.
type Engine struct {
	ID       EngineID
	Version  string
	Location Location
	Priority int
}

// Segment is a timed span of transcript text. Offsets are relative to the
// chunk start.
type Segment struct {
	StartMs    int64   `json:"start_ms"`
	EndMs      int64   `json:"end_ms"`
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence"`
}

// TranscriptJob is a pending transcription of one chunk by one engine.
type TranscriptJob struct {
	Chunk    Chunk
	Engine   EngineID
	Attempts int
}

// Transcript is one engine's text for one chunk. A chunk can hold many,
// one per engine, version, and model.
type Transcript struct {
	ChunkID       chunkid.ID
	Engine        EngineID
	EngineVersion string
	Model         string
	Language      string
	Text          string
	Segments      []Segment
}

// Hit is one search result.
type Hit struct {
	ChunkID     chunkid.ID `json:"-"`
	StartedAtMs int64      `json:"started_at_ms"`
	StartMs     int64      `json:"start_ms"`
	EndMs       int64      `json:"end_ms"`
	Text        string     `json:"text"`
}

// EventKind classifies an Event.
type EventKind string

// Event kinds.
const (
	EventChunkSaved      EventKind = "chunk_saved"
	EventChunkUploaded   EventKind = "chunk_uploaded"
	EventChunkDeleted    EventKind = "chunk_deleted"
	EventTranscriptSaved EventKind = "transcript_saved"
	EventError           EventKind = "error"
)

// Event reports something the core did, for the platform UI.
type Event struct {
	Kind    EventKind
	ChunkID string
	Message string
	AtMs    int64
}
