package ingest_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/brian-nunez/bkit/objex"
	"github.com/brian-nunez/bkit/objex/drivers/memory"

	"github.com/brian-nunez/earshot/api/chunkid"
	wire "github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/server/ingest"
	"github.com/brian-nunez/earshot/server/store"
)

const (
	token      = "secret-token"
	bucketName = "earshot-test"
	deviceID   = "device-1"
)

var errBoom = errors.New("boom")

// fakeStore is an in-memory ingest.Store.
type fakeStore struct {
	mu        sync.Mutex
	chunks    map[string]store.Chunk
	chunkErr  error
	recordErr error
	records   int
}

func newFakeStore() *fakeStore {
	return &fakeStore{chunks: map[string]store.Chunk{}}
}

func (s *fakeStore) Chunk(_ context.Context, id string) (store.Chunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chunkErr != nil {
		return store.Chunk{}, s.chunkErr
	}
	c, ok := s.chunks[id]
	if !ok {
		return store.Chunk{}, store.ErrNotFound
	}
	return c, nil
}

func (s *fakeStore) RecordChunk(_ context.Context, c store.Chunk) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records++
	if s.recordErr != nil {
		return false, s.recordErr
	}
	if prev, ok := s.chunks[c.ID]; ok {
		if !bytes.Equal(prev.SHA256, c.SHA256) {
			return false, store.ErrConflict
		}
		return false, nil
	}
	s.chunks[c.ID] = c
	return true, nil
}

func (s *fakeStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.chunks)
}

// faultyBucket injects failures into an objex.Bucket.
type faultyBucket struct {
	objex.Bucket
	putErr  error
	statErr error
}

func (b *faultyBucket) Put(ctx context.Context, key string, r io.Reader, opts ...objex.PutOption) (objex.ObjectInfo, error) {
	if b.putErr != nil {
		return objex.ObjectInfo{}, b.putErr
	}
	return b.Bucket.Put(ctx, key, r, opts...)
}

func (b *faultyBucket) Stat(ctx context.Context, key string) (objex.ObjectInfo, error) {
	if b.statErr != nil {
		return objex.ObjectInfo{}, b.statErr
	}
	return b.Bucket.Stat(ctx, key)
}

// authFunc adapts a function to ingest.Authenticator.
type authFunc func(*http.Request) error

func (f authFunc) Authenticate(r *http.Request) error { return f(r) }

type env struct {
	store   *fakeStore
	bucket  *faultyBucket
	handler *ingest.Handler
}

func newEnv(t *testing.T) *env {
	t.Helper()
	client := memory.New()
	if err := client.CreateBucket(t.Context(), bucketName); err != nil {
		t.Fatal(err)
	}
	auth, err := ingest.NewStaticTokens(token, "other-token")
	if err != nil {
		t.Fatal(err)
	}
	e := &env{store: newFakeStore(), bucket: &faultyBucket{Bucket: client.Bucket(bucketName)}}
	e.handler, err = ingest.New(ingest.Config{Store: e.store, Bucket: e.bucket, BucketName: bucketName, Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func newChunk(tb testing.TB, seq int, body []byte) wire.Chunk {
	tb.Helper()
	session, err := chunkid.NewSessionID(1_700_000_000_000, [10]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10})
	if err != nil {
		tb.Fatal(err)
	}
	id, err := chunkid.New(session, seq)
	if err != nil {
		tb.Fatal(err)
	}
	return wire.Chunk{
		ID:          id,
		DeviceID:    deviceID,
		StartedAtMs: 1_700_000_000_000 + int64(seq)*30_000,
		DurationMs:  30_000,
		SHA256:      sha256.Sum256(body),
		Codec:       wire.CodecOpus,
	}
}

func newRequest(c wire.Chunk, body io.Reader) *http.Request {
	r := httptest.NewRequest(http.MethodPut, c.Path(), body)
	c.WriteHeaders(r.Header)
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

func (e *env) do(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	return w
}

func (e *env) objects(t *testing.T) []objex.ObjectInfo {
	t.Helper()
	var out []objex.ObjectInfo
	for info, err := range e.bucket.List(t.Context()) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, info)
	}
	return out
}

func decodeAck(t *testing.T, w *httptest.ResponseRecorder) wire.Ack {
	t.Helper()
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var fields map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &fields); err != nil {
		t.Fatalf("ack body %q: %v", w.Body.String(), err)
	}
	if len(fields) != 2 {
		t.Fatalf("ack fields = %v, want exactly chunk_id and duplicate", fields)
	}
	if _, ok := fields["chunk_id"].(string); !ok {
		t.Fatalf("chunk_id = %#v, want a string", fields["chunk_id"])
	}
	if _, ok := fields["duplicate"].(bool); !ok {
		t.Fatalf("duplicate = %#v, want a bool", fields["duplicate"])
	}
	var ack wire.Ack
	if err := json.Unmarshal(w.Body.Bytes(), &ack); err != nil {
		t.Fatal(err)
	}
	return ack
}

func TestUploadStoresChunk(t *testing.T) {
	e := newEnv(t)
	body := []byte("opus audio")
	c := newChunk(t, 7, body)
	w := e.do(newRequest(c, bytes.NewReader(body)))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	ack := decodeAck(t, w)
	if ack.ChunkID != c.ID.String() || ack.Duplicate {
		t.Fatalf("ack = %+v", ack)
	}
	got, err := e.store.Chunk(t.Context(), c.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	wantKey := "chunks/" + deviceID + "/" + string(c.ID.Session) + "/" + c.ID.String() + ".opus"
	want := store.Chunk{
		ID: c.ID.String(), SessionID: string(c.ID.Session), Seq: 7, DeviceID: deviceID,
		StartedAtMs: c.StartedAtMs, DurationMs: 30_000, Codec: "opus", ByteSize: int64(len(body)),
		SHA256: c.SHA256[:], Bucket: bucketName, ObjectKey: wantKey,
	}
	if got.ObjectKey != want.ObjectKey || got.ID != want.ID || got.SessionID != want.SessionID ||
		got.Seq != want.Seq || got.DeviceID != want.DeviceID || got.StartedAtMs != want.StartedAtMs ||
		got.DurationMs != want.DurationMs || got.Codec != want.Codec || got.ByteSize != want.ByteSize ||
		!bytes.Equal(got.SHA256, want.SHA256) || got.Bucket != want.Bucket {
		t.Fatalf("chunk = %+v, want %+v", got, want)
	}
	obj, err := e.bucket.Get(t.Context(), wantKey)
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Close()
	stored, err := io.ReadAll(obj)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, body) || obj.Info.ContentType != wire.CodecOpus.ContentType() {
		t.Fatalf("object = %q (%s)", stored, obj.Info.ContentType)
	}
}

// TestLargestChunkIsAccepted pins the size limit: a body of exactly
// MaxChunkBytes, declared and streamed, is stored.
func TestLargestChunkIsAccepted(t *testing.T) {
	e := newEnv(t)
	body := bytes.Repeat([]byte{7}, wire.MaxChunkBytes)
	c := newChunk(t, 8, body)
	r := newRequest(c, bytes.NewReader(body))
	r.ContentLength = wire.MaxChunkBytes
	if w := e.do(r); w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
}

// TestReuploadIsIdempotent proves the invariant that re-uploading a chunk
// never creates a second chunk row or object.
func TestReuploadIsIdempotent(t *testing.T) {
	e := newEnv(t)
	body := []byte("audio")
	c := newChunk(t, 1, body)
	for i := range 5 {
		w := e.do(newRequest(c, bytes.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("upload %d: status %d", i, w.Code)
		}
		if ack := decodeAck(t, w); ack.Duplicate != (i > 0) {
			t.Fatalf("upload %d: duplicate = %v", i, ack.Duplicate)
		}
	}
	if n := e.store.count(); n != 1 {
		t.Fatalf("chunk rows = %d, want 1", n)
	}
	if objs := e.objects(t); len(objs) != 1 {
		t.Fatalf("objects = %d, want 1", len(objs))
	}
}

func TestConcurrentUploadsStoreOnce(t *testing.T) {
	e := newEnv(t)
	body := []byte("audio")
	c := newChunk(t, 2, body)
	var wg sync.WaitGroup
	var mu sync.Mutex
	fresh := 0
	for range 16 {
		wg.Go(func() {
			w := e.do(newRequest(c, bytes.NewReader(body)))
			if w.Code != http.StatusOK {
				t.Errorf("status %d: %s", w.Code, w.Body)
				return
			}
			var ack wire.Ack
			if err := json.Unmarshal(w.Body.Bytes(), &ack); err != nil {
				t.Error(err)
				return
			}
			if !ack.Duplicate {
				mu.Lock()
				fresh++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if fresh != 1 || e.store.count() != 1 || len(e.objects(t)) != 1 {
		t.Fatalf("fresh acks %d, rows %d, objects %d; want 1 each", fresh, e.store.count(), len(e.objects(t)))
	}
}

func TestConflictingReupload(t *testing.T) {
	e := newEnv(t)
	body := []byte("audio")
	c := newChunk(t, 3, body)
	if w := e.do(newRequest(c, bytes.NewReader(body))); w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	other := []byte("different audio")
	c2 := c
	c2.SHA256 = sha256.Sum256(other)
	w := e.do(newRequest(c2, bytes.NewReader(other)))
	assertError(t, w, http.StatusConflict)
	if objs := e.objects(t); len(objs) != 1 {
		t.Fatalf("objects = %d", len(objs))
	}
}

// TestObjectWithoutRow finishes an upload whose earlier attempt stored the
// object but not the chunk row.
func TestObjectWithoutRow(t *testing.T) {
	e := newEnv(t)
	body := []byte("audio")
	c := newChunk(t, 4, body)
	e.store.recordErr = errBoom
	assertError(t, e.do(newRequest(c, bytes.NewReader(body))), http.StatusInternalServerError)
	e.store.recordErr = nil
	w := e.do(newRequest(c, bytes.NewReader(body)))
	if w.Code != http.StatusOK || decodeAck(t, w).Duplicate {
		t.Fatalf("status %d, body %s", w.Code, w.Body)
	}

	// The same object with different content conflicts.
	other := []byte("other")
	c5 := newChunk(t, 5, body)
	e.store.recordErr = errBoom
	e.do(newRequest(c5, bytes.NewReader(body)))
	e.store.recordErr = nil
	c5.SHA256 = sha256.Sum256(other)
	assertError(t, e.do(newRequest(c5, bytes.NewReader(other))), http.StatusConflict)
}

func assertError(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d; body %s", w.Code, status, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["error"] == "" || len(body) != 1 {
		t.Fatalf("error body %q: %v", w.Body.String(), err)
	}
}

// errReader fails every read.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errBoom }

// chunkMaker builds a valid chunk for seq and body.
type chunkMaker func(seq int, body []byte) wire.Chunk

func TestErrorContract(t *testing.T) {
	body := []byte("audio")
	tests := []struct {
		name   string
		status int
		setup  func(e *env)
		req    func(mk chunkMaker) *http.Request
		header map[string]string
	}{
		{
			name: "path outside endpoint", status: http.StatusNotFound,
			req: func(mk chunkMaker) *http.Request {
				r := newRequest(mk(1, body), bytes.NewReader(body))
				r.URL.Path = "/v2/other"
				return r
			},
		},
		{
			name: "wrong method", status: http.StatusMethodNotAllowed, header: map[string]string{"Allow": "PUT"},
			req: func(mk chunkMaker) *http.Request {
				r := newRequest(mk(1, body), bytes.NewReader(body))
				r.Method = http.MethodPost
				return r
			},
		},
		{
			name: "missing token", status: http.StatusUnauthorized,
			header: map[string]string{"WWW-Authenticate": `Bearer realm="earshot"`},
			req: func(mk chunkMaker) *http.Request {
				r := newRequest(mk(1, body), bytes.NewReader(body))
				r.Header.Del("Authorization")
				return r
			},
		},
		{
			name: "wrong token", status: http.StatusUnauthorized,
			req: func(mk chunkMaker) *http.Request {
				r := newRequest(mk(1, body), bytes.NewReader(body))
				r.Header.Set("Authorization", "Bearer nope")
				return r
			},
		},
		{
			name: "invalid chunk id", status: http.StatusBadRequest,
			req: func(mk chunkMaker) *http.Request {
				r := newRequest(mk(1, body), bytes.NewReader(body))
				r.URL.Path = wire.PathChunks + "bad"
				return r
			},
		},
		{
			name: "unsafe device id", status: http.StatusBadRequest,
			req: func(mk chunkMaker) *http.Request {
				c := mk(1, body)
				c.DeviceID = "../etc"
				return newRequest(c, bytes.NewReader(body))
			},
		},
		{
			name: "dot device id", status: http.StatusBadRequest,
			req: func(mk chunkMaker) *http.Request {
				c := mk(1, body)
				c.DeviceID = ".."
				return newRequest(c, bytes.NewReader(body))
			},
		},
		{
			name: "declared length too large", status: http.StatusRequestEntityTooLarge,
			req: func(mk chunkMaker) *http.Request {
				r := newRequest(mk(1, body), bytes.NewReader(body))
				r.ContentLength = wire.MaxChunkBytes + 1
				return r
			},
		},
		{
			name: "streamed body too large", status: http.StatusRequestEntityTooLarge,
			req: func(mk chunkMaker) *http.Request {
				big := make([]byte, wire.MaxChunkBytes+1)
				r := newRequest(mk(1, big), bytes.NewReader(big))
				r.ContentLength = -1
				return r
			},
		},
		{
			name: "unreadable body", status: http.StatusBadRequest,
			req: func(mk chunkMaker) *http.Request {
				return newRequest(mk(1, body), errReader{})
			},
		},
		{
			name: "empty body", status: http.StatusBadRequest,
			req: func(mk chunkMaker) *http.Request {
				return newRequest(mk(1, nil), http.NoBody)
			},
		},
		{
			name: "sha mismatch", status: http.StatusBadRequest,
			req: func(mk chunkMaker) *http.Request {
				return newRequest(mk(1, body), strings.NewReader("tampered"))
			},
		},
		{
			name: "store read fails", status: http.StatusInternalServerError,
			setup: func(e *env) { e.store.chunkErr = errBoom },
			req: func(mk chunkMaker) *http.Request {
				return newRequest(mk(1, body), bytes.NewReader(body))
			},
		},
		{
			name: "bucket put fails", status: http.StatusInternalServerError,
			setup: func(e *env) { e.bucket.putErr = errBoom },
			req: func(mk chunkMaker) *http.Request {
				return newRequest(mk(1, body), bytes.NewReader(body))
			},
		},
		{
			name: "bucket stat fails", status: http.StatusInternalServerError,
			setup: func(e *env) {
				e.bucket.putErr = objex.ErrPreconditionFailed
				e.bucket.statErr = errBoom
			},
			req: func(mk chunkMaker) *http.Request {
				return newRequest(mk(1, body), bytes.NewReader(body))
			},
		},
		{
			name: "store conflict", status: http.StatusConflict,
			setup: func(e *env) { e.store.recordErr = store.ErrConflict },
			req: func(mk chunkMaker) *http.Request {
				return newRequest(mk(1, body), bytes.NewReader(body))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			if tt.setup != nil {
				tt.setup(e)
			}
			w := e.do(tt.req(func(seq int, b []byte) wire.Chunk { return newChunk(t, seq, b) }))
			assertError(t, w, tt.status)
			for k, v := range tt.header {
				if got := w.Header().Get(k); got != v {
					t.Errorf("%s = %q, want %q", k, got, v)
				}
			}
		})
	}
}

func TestAuthenticatorFailure(t *testing.T) {
	client := memory.New()
	h, err := ingest.New(ingest.Config{
		Store: newFakeStore(), Bucket: client.Bucket("b"), BucketName: "b",
		Auth: authFunc(func(*http.Request) error { return errBoom }),
	})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("audio")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, newRequest(newChunk(t, 1, body), bytes.NewReader(body)))
	assertError(t, w, http.StatusInternalServerError)
}

func TestNewRejectsIncompleteConfig(t *testing.T) {
	client := memory.New()
	auth, err := ingest.NewStaticTokens(token)
	if err != nil {
		t.Fatal(err)
	}
	full := ingest.Config{Store: newFakeStore(), Bucket: client.Bucket("b"), BucketName: "b", Auth: auth}
	for name, mutate := range map[string]func(*ingest.Config){
		"store":       func(c *ingest.Config) { c.Store = nil },
		"bucket":      func(c *ingest.Config) { c.Bucket = nil },
		"bucket name": func(c *ingest.Config) { c.BucketName = "" },
		"auth":        func(c *ingest.Config) { c.Auth = nil },
	} {
		cfg := full
		mutate(&cfg)
		if _, err := ingest.New(cfg); !errors.Is(err, ingest.ErrInvalidConfig) {
			t.Errorf("missing %s: err = %v", name, err)
		}
	}
}

func TestStaticTokens(t *testing.T) {
	if _, err := ingest.NewStaticTokens(); !errors.Is(err, ingest.ErrInvalidConfig) {
		t.Fatalf("no tokens: %v", err)
	}
	if _, err := ingest.NewStaticTokens("a", ""); !errors.Is(err, ingest.ErrInvalidConfig) {
		t.Fatalf("empty token: %v", err)
	}
	a, err := ingest.NewStaticTokens("alpha", "beta")
	if err != nil {
		t.Fatal(err)
	}
	for header, ok := range map[string]bool{
		"Bearer alpha": true,
		"bearer beta":  true,
		"Bearer gamma": false,
		"Bearer ":      false,
		"Basic alpha":  false,
		"alpha":        false,
		"":             false,
	} {
		r := httptest.NewRequest(http.MethodPut, "/", http.NoBody)
		if header != "" {
			r.Header.Set("Authorization", header)
		}
		err := a.Authenticate(r)
		if ok && err != nil {
			t.Errorf("%q: %v", header, err)
		}
		if !ok && !errors.Is(err, ingest.ErrUnauthorized) {
			t.Errorf("%q: err = %v, want ErrUnauthorized", header, err)
		}
	}
}

// FuzzHandler feeds arbitrary paths, headers, and bodies to the handler.
// Every response must use a contract status and a JSON body, and a success
// must mean the exact body was stored under the acked chunk ID.
func FuzzHandler(f *testing.F) {
	body := []byte("audio")
	c := newChunk(f, 9, body)
	f.Add(c.Path(), c.DeviceID, strconv.FormatInt(c.StartedAtMs, 10), "30000", "", string(c.Codec), body, true)
	f.Add(c.Path(), "dev", "1", "1", "00", "wav", []byte{}, false)
	f.Add("/v1/chunks/x", "", "-1", "abc", "zz", "mp3", []byte("x"), true)
	allowed := map[int]bool{
		http.StatusOK: true, http.StatusBadRequest: true, http.StatusUnauthorized: true,
		http.StatusNotFound: true, http.StatusConflict: true, http.StatusRequestEntityTooLarge: true,
	}
	f.Fuzz(func(t *testing.T, path, device, started, duration, sum, codec string, payload []byte, fixSum bool) {
		e := newEnv(t)
		r := httptest.NewRequest(http.MethodPut, "/", bytes.NewReader(payload))
		r.URL.Path = path
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set(wire.HeaderDeviceID, device)
		r.Header.Set(wire.HeaderStartedAt, started)
		r.Header.Set(wire.HeaderDuration, duration)
		r.Header.Set(wire.HeaderCodec, codec)
		if fixSum {
			s := sha256.Sum256(payload)
			sum = hex.EncodeToString(s[:])
		}
		r.Header.Set(wire.HeaderSHA256, sum)
		w := e.do(r)
		if !allowed[w.Code] {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		if w.Header().Get("Content-Type") != "application/json" || !json.Valid(w.Body.Bytes()) {
			t.Fatalf("response %q is not JSON", w.Body.String())
		}
		if w.Code != http.StatusOK {
			return
		}
		var ack wire.Ack
		if err := json.Unmarshal(w.Body.Bytes(), &ack); err != nil {
			t.Fatal(err)
		}
		got, err := e.store.Chunk(t.Context(), ack.ChunkID)
		if err != nil {
			t.Fatal(err)
		}
		obj, err := e.bucket.Get(t.Context(), got.ObjectKey)
		if err != nil {
			t.Fatal(err)
		}
		defer obj.Close()
		stored, err := io.ReadAll(obj)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(stored, payload) {
			t.Fatalf("stored %q, sent %q", stored, payload)
		}
	})
}
