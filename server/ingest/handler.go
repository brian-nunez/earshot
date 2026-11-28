package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/brian-nunez/bkit/objex"

	wire "github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/server/store"
)

// metaSHA256 is the object metadata key that holds the audio's hex SHA-256.
const metaSHA256 = "sha256"

// Store records uploaded chunks. *store.Store implements it.
type Store interface {
	// Chunk returns the stored chunk with id, or an error matching
	// store.ErrNotFound.
	Chunk(ctx context.Context, id string) (store.Chunk, error)
	// RecordChunk stores c and enqueues its transcription. It reports false
	// when the same chunk was already stored, and fails with
	// store.ErrConflict when the stored chunk has different content.
	RecordChunk(ctx context.Context, c store.Chunk) (bool, error)
}

// Config configures a Handler. Every field is required.
type Config struct {
	// Store records chunk metadata.
	Store Store
	// Bucket holds chunk audio.
	Bucket objex.Bucket
	// BucketName names Bucket in chunk records.
	BucketName string
	// Auth admits or rejects each request.
	Auth Authenticator
}

// Handler serves PUT /v1/chunks/<chunk-id>. Create one with New.
type Handler struct {
	cfg Config
}

// New returns a Handler. It fails with ErrInvalidConfig when a field of cfg
// is missing.
func New(cfg Config) (*Handler, error) {
	switch {
	case cfg.Store == nil:
		return nil, fmt.Errorf("%w: no store", ErrInvalidConfig)
	case cfg.Bucket == nil:
		return nil, fmt.Errorf("%w: no bucket", ErrInvalidConfig)
	case cfg.BucketName == "":
		return nil, fmt.Errorf("%w: no bucket name", ErrInvalidConfig)
	case cfg.Auth == nil:
		return nil, fmt.Errorf("%w: no authenticator", ErrInvalidConfig)
	}
	return &Handler{cfg: cfg}, nil
}

// httpError is a failure with the status and message the client sees.
type httpError struct {
	status int
	msg    string
}

// fail returns an httpError.
func fail(status int, format string, args ...any) *httpError {
	return &httpError{status: status, msg: fmt.Sprintf(format, args...)}
}

// internal is the httpError for a storage failure. Its message hides the
// cause, which may name infrastructure.
var internal = &httpError{status: http.StatusInternalServerError, msg: "internal error"}

// ServeHTTP handles one upload.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ack, herr := h.serve(w, r)
	if herr != nil {
		switch herr.status {
		case http.StatusMethodNotAllowed:
			w.Header().Set("Allow", http.MethodPut)
		case http.StatusUnauthorized:
			w.Header().Set("WWW-Authenticate", `Bearer realm="earshot"`)
		}
		writeJSON(w, herr.status, map[string]string{"error": herr.msg})
		return
	}
	writeJSON(w, http.StatusOK, ack)
}

// serve validates and stores the upload in r.
func (h *Handler) serve(w http.ResponseWriter, r *http.Request) (wire.Ack, *httpError) {
	if !strings.HasPrefix(r.URL.Path, wire.PathChunks) {
		return wire.Ack{}, fail(http.StatusNotFound, "not found")
	}
	if r.Method != http.MethodPut {
		return wire.Ack{}, fail(http.StatusMethodNotAllowed, "method %s not allowed", r.Method)
	}
	if err := h.cfg.Auth.Authenticate(r); err != nil {
		if errors.Is(err, ErrUnauthorized) {
			return wire.Ack{}, fail(http.StatusUnauthorized, "unauthorized")
		}
		return wire.Ack{}, internal
	}
	c, err := wire.Parse(r.URL.Path, r.Header)
	if err != nil {
		return wire.Ack{}, fail(http.StatusBadRequest, "%v", err)
	}
	if r.ContentLength > wire.MaxChunkBytes {
		return wire.Ack{}, fail(http.StatusRequestEntityTooLarge, "chunk exceeds %d bytes", wire.MaxChunkBytes)
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, wire.MaxChunkBytes))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return wire.Ack{}, fail(http.StatusRequestEntityTooLarge, "chunk exceeds %d bytes", wire.MaxChunkBytes)
		}
		return wire.Ack{}, fail(http.StatusBadRequest, "read body: %v", err)
	}
	if len(body) == 0 {
		return wire.Ack{}, fail(http.StatusBadRequest, "empty chunk")
	}
	if sha256.Sum256(body) != c.SHA256 {
		return wire.Ack{}, fail(http.StatusBadRequest, "body does not match %s", wire.HeaderSHA256)
	}
	return h.store(r.Context(), c, body)
}

// store writes the audio and the chunk record, or recognizes a duplicate.
func (h *Handler) store(ctx context.Context, c wire.Chunk, body []byte) (wire.Ack, *httpError) {
	id := c.ID.String()
	sum := hex.EncodeToString(c.SHA256[:])
	prev, err := h.cfg.Store.Chunk(ctx, id)
	switch {
	case err == nil:
		if !bytes.Equal(prev.SHA256, c.SHA256[:]) {
			return wire.Ack{}, fail(http.StatusConflict, "chunk %s is stored with different content", id)
		}
		return wire.Ack{ChunkID: id, Duplicate: true}, nil
	case !errors.Is(err, store.ErrNotFound):
		return wire.Ack{}, internal
	}
	key := "chunks/" + c.DeviceID + "/" + string(c.ID.Session) + "/" + id + "." + string(c.Codec)
	_, err = h.cfg.Bucket.Put(ctx, key, bytes.NewReader(body),
		objex.WithContentType(c.Codec.ContentType()),
		objex.WithSize(int64(len(body))),
		objex.WithMetadata(map[string]string{metaSHA256: sum}),
		objex.IfNotExists())
	if errors.Is(err, objex.ErrPreconditionFailed) {
		// An earlier or concurrent upload wrote the object. Its content
		// decides whether this upload may finish recording it.
		info, statErr := h.cfg.Bucket.Stat(ctx, key)
		if statErr != nil {
			return wire.Ack{}, internal
		}
		if info.Metadata[metaSHA256] != sum {
			return wire.Ack{}, fail(http.StatusConflict, "chunk %s is stored with different content", id)
		}
		err = nil
	}
	if err != nil {
		return wire.Ack{}, internal
	}
	created, err := h.cfg.Store.RecordChunk(ctx, store.Chunk{
		ID:          id,
		SessionID:   string(c.ID.Session),
		Seq:         c.ID.Seq,
		DeviceID:    c.DeviceID,
		StartedAtMs: c.StartedAtMs,
		DurationMs:  c.DurationMs,
		Codec:       string(c.Codec),
		ByteSize:    int64(len(body)),
		SHA256:      c.SHA256[:],
		Bucket:      h.cfg.BucketName,
		ObjectKey:   key,
	})
	if errors.Is(err, store.ErrConflict) {
		return wire.Ack{}, fail(http.StatusConflict, "chunk %s is stored with different content", id)
	}
	if err != nil {
		return wire.Ack{}, internal
	}
	return wire.Ack{ChunkID: id, Duplicate: !created}, nil
}

// writeJSON writes v as the JSON response body with status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	// The status is sent; a failed write means the client went away.
	_ = json.NewEncoder(w).Encode(v)
}
