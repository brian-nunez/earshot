package ingest

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/brian-nunez/earshot/api/chunkid"
)

// Wire constants for the chunk upload endpoint.
const (
	// PathChunks is the route a device PUTs one chunk to, followed by the
	// chunk ID: PUT /v1/chunks/<chunk-id>.
	PathChunks = "/v1/chunks/"

	// HeaderDeviceID carries the uploading device's ID.
	HeaderDeviceID = "X-Earshot-Device-Id"
	// HeaderStartedAt carries the chunk's start as Unix milliseconds.
	HeaderStartedAt = "X-Earshot-Started-At-Ms"
	// HeaderDuration carries the chunk's duration in milliseconds.
	HeaderDuration = "X-Earshot-Duration-Ms"
	// HeaderSHA256 carries the lowercase hex SHA-256 of the request body.
	HeaderSHA256 = "X-Earshot-Sha256"
	// HeaderCodec carries the chunk's codec name.
	HeaderCodec = "X-Earshot-Codec"

	// MaxChunkBytes is the largest body the server accepts for one chunk.
	MaxChunkBytes = 8 << 20
	// MaxDurationMs is the longest duration a chunk may declare.
	MaxDurationMs = 5 * 60 * 1000
	// maxDeviceIDLen bounds the device ID header.
	maxDeviceIDLen = 128
)

// Codec names a chunk's audio encoding.
type Codec string

// Supported codecs.
const (
	// CodecWAV is 16-bit little-endian PCM in a RIFF/WAVE container.
	CodecWAV Codec = "wav"
	// CodecOpus is Opus in an Ogg container.
	CodecOpus Codec = "opus"
)

// ContentType returns the MIME type for the codec.
func (c Codec) ContentType() string {
	switch c {
	case CodecOpus:
		return "audio/ogg; codecs=opus"
	default:
		return "audio/wav"
	}
}

// HeaderReader reads request headers. http.Header implements it.
type HeaderReader interface {
	Get(key string) string
}

// HeaderWriter sets request headers. http.Header implements it.
type HeaderWriter interface {
	Set(key, value string)
}

// ErrInvalidChunk reports chunk metadata that fails validation.
var ErrInvalidChunk = errors.New("ingest: invalid chunk")

// Chunk is the metadata sent with one uploaded chunk.
type Chunk struct {
	ID          chunkid.ID
	DeviceID    string
	StartedAtMs int64
	DurationMs  int64
	SHA256      [32]byte
	Codec       Codec
}

// Path returns the request path for the chunk.
func (c Chunk) Path() string {
	return PathChunks + c.ID.String()
}

// WriteHeaders sets the chunk's metadata headers on h.
func (c Chunk) WriteHeaders(h HeaderWriter) {
	h.Set(HeaderDeviceID, c.DeviceID)
	h.Set(HeaderStartedAt, strconv.FormatInt(c.StartedAtMs, 10))
	h.Set(HeaderDuration, strconv.FormatInt(c.DurationMs, 10))
	h.Set(HeaderSHA256, hex.EncodeToString(c.SHA256[:]))
	h.Set(HeaderCodec, string(c.Codec))
	h.Set("Content-Type", c.Codec.ContentType())
}

// Parse reads and validates the chunk metadata of an upload request from
// its path and headers. The body is not read.
func Parse(path string, h HeaderReader) (Chunk, error) {
	raw, ok := strings.CutPrefix(path, PathChunks)
	if !ok {
		return Chunk{}, fmt.Errorf("%w: path %q", ErrInvalidChunk, path)
	}
	id, err := chunkid.Parse(raw)
	if err != nil {
		return Chunk{}, fmt.Errorf("%w: %w", ErrInvalidChunk, err)
	}
	c := Chunk{ID: id, DeviceID: h.Get(HeaderDeviceID), Codec: Codec(h.Get(HeaderCodec))}
	if !ValidDeviceID(c.DeviceID) {
		return Chunk{}, fmt.Errorf("%w: device id %q", ErrInvalidChunk, c.DeviceID)
	}
	if c.StartedAtMs, err = parseMillis(h, HeaderStartedAt, 1<<48-1); err != nil {
		return Chunk{}, err
	}
	if c.DurationMs, err = parseMillis(h, HeaderDuration, MaxDurationMs); err != nil {
		return Chunk{}, err
	}
	if c.Codec != CodecWAV && c.Codec != CodecOpus {
		return Chunk{}, fmt.Errorf("%w: codec %q", ErrInvalidChunk, c.Codec)
	}
	sum := h.Get(HeaderSHA256)
	if len(sum) != 2*len(c.SHA256) || strings.ToLower(sum) != sum {
		return Chunk{}, fmt.Errorf("%w: sha256 %q", ErrInvalidChunk, sum)
	}
	if _, err := hex.Decode(c.SHA256[:], []byte(sum)); err != nil {
		return Chunk{}, fmt.Errorf("%w: sha256 %q", ErrInvalidChunk, sum)
	}
	return c, nil
}

// ValidDeviceID reports whether id is a usable device ID: 1 to 128 ASCII
// letters, digits, '.', '_', or '-', and not "." or "..". The server uses
// device IDs in object keys, so devices must generate IDs that pass.
func ValidDeviceID(id string) bool {
	if id == "" || len(id) > maxDeviceIDLen || id == "." || id == ".." {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// parseMillis reads a canonical non-negative decimal header no larger than
// limit.
func parseMillis(h HeaderReader, name string, limit int64) (int64, error) {
	v := h.Get(name)
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 || n > limit || strconv.FormatInt(n, 10) != v {
		return 0, fmt.Errorf("%w: %s %q", ErrInvalidChunk, name, v)
	}
	return n, nil
}

// Ack is the JSON body the server returns once a chunk is stored durably.
// A device deletes its copy only after it receives an Ack for the chunk.
type Ack struct {
	ChunkID string `json:"chunk_id"`
	// Duplicate is true when the server already held this chunk.
	Duplicate bool `json:"duplicate"`
}
