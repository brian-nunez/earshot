package transcribe_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brian-nunez/bkit/objex"
	"github.com/brian-nunez/bkit/objex/drivers/memory"

	wire "github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/server/store"
	"github.com/brian-nunez/earshot/server/transcribe"
)

var errBoom = errors.New("boom")

// call records one job outcome.
type call struct {
	kind   string
	job    store.Job
	delay  time.Duration
	reason string
	result store.Result
}

// fakeStore is a scripted transcribe.Store.
type fakeStore struct {
	mu       sync.Mutex
	claims   func(n int, engines []string) ([]store.Job, error)
	claimN   int
	calls    []call
	synced   []store.Engine
	syncErr  error
	enqErr   error
	enqN     int64
	outErr   error
	ctxErr   error
	enqueued []string
}

func (s *fakeStore) SyncServerEngines(_ context.Context, engines []store.Engine) error {
	s.synced = engines
	return s.syncErr
}

func (s *fakeStore) ClaimJobs(_ context.Context, worker string, engines []string, lease time.Duration, limit int) ([]store.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claimN++
	if worker == "" || lease <= 0 || limit != 1 {
		return nil, errors.New("bad claim arguments")
	}
	if s.claims == nil {
		return nil, nil
	}
	return s.claims(s.claimN, engines)
}

func (s *fakeStore) record(ctx context.Context, c call) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, c)
	s.ctxErr = ctx.Err()
	return s.outErr
}

func (s *fakeStore) CompleteJob(ctx context.Context, j store.Job, r store.Result) error {
	return s.record(ctx, call{kind: "complete", job: j, result: r})
}

func (s *fakeStore) RetryJob(ctx context.Context, j store.Job, delay time.Duration, reason string) error {
	return s.record(ctx, call{kind: "retry", job: j, delay: delay, reason: reason})
}

func (s *fakeStore) FailJob(ctx context.Context, j store.Job, reason string) error {
	return s.record(ctx, call{kind: "fail", job: j, reason: reason})
}

func (s *fakeStore) EnqueueJobs(_ context.Context, engineID, model string, _ store.Filter) (int64, error) {
	s.enqueued = append(s.enqueued, engineID+"/"+model)
	return s.enqN, s.enqErr
}

func (s *fakeStore) only(t *testing.T) call {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) != 1 {
		t.Fatalf("calls = %+v, want 1", s.calls)
	}
	return s.calls[0]
}

// fakeEngine is a scripted transcribe.Engine.
type fakeEngine struct {
	id, version string
	priority    int
	run         func(ctx context.Context, req transcribe.Request) (transcribe.Transcript, error)
}

func (e *fakeEngine) ID() string      { return e.id }
func (e *fakeEngine) Version() string { return e.version }
func (e *fakeEngine) Priority() int   { return e.priority }

func (e *fakeEngine) Transcribe(ctx context.Context, req transcribe.Request) (transcribe.Transcript, error) {
	return e.run(ctx, req)
}

func newEngine(run func(context.Context, transcribe.Request) (transcribe.Transcript, error)) *fakeEngine {
	return &fakeEngine{id: "server.fake", version: "1.0", priority: transcribe.PriorityServer, run: run}
}

// faultyBucket injects Get failures.
type faultyBucket struct {
	objex.Bucket
	getErr error
	// body, when set, replaces every object's contents.
	body io.Reader
}

func (b *faultyBucket) Get(ctx context.Context, key string, opts ...objex.GetOption) (*objex.Object, error) {
	if b.getErr != nil {
		return nil, b.getErr
	}
	if b.body != nil {
		return &objex.Object{ReadCloser: io.NopCloser(b.body)}, nil
	}
	return b.Bucket.Get(ctx, key, opts...)
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

const audioKey = "chunks/d/s/c.opus"

func newBucket(t *testing.T, audio []byte) *faultyBucket {
	t.Helper()
	client := memory.New()
	if err := client.CreateBucket(t.Context(), "audio"); err != nil {
		t.Fatal(err)
	}
	b := client.Bucket("audio")
	if audio != nil {
		if _, err := b.Put(t.Context(), audioKey, bytes.NewReader(audio)); err != nil {
			t.Fatal(err)
		}
	}
	return &faultyBucket{Bucket: b}
}

func job(attempts int) store.Job {
	return store.Job{
		ID: 42, ChunkID: "c", EngineID: "server.fake", Model: "base", Attempts: attempts,
		LockedBy: "w1", Codec: "opus", Bucket: "b", ObjectKey: audioKey,
	}
}

func newWorker(t *testing.T, s *fakeStore, b objex.Bucket, engines ...transcribe.Engine) *transcribe.Worker {
	t.Helper()
	w, err := transcribe.NewWorker(transcribe.Config{
		Store: s, Bucket: b, ID: "w1", MaxAttempts: 3,
		BaseBackoff: time.Second, MaxBackoff: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Register(engines...); err != nil {
		t.Fatal(err)
	}
	return w
}

func claimOnce(j store.Job) func(int, []string) ([]store.Job, error) {
	return func(n int, _ []string) ([]store.Job, error) {
		if n == 1 {
			return []store.Job{j}, nil
		}
		return nil, nil
	}
}

func TestRunOnceCompletesJob(t *testing.T) {
	audio := []byte("opus bytes")
	s := &fakeStore{claims: claimOnce(job(1))}
	e := newEngine(func(_ context.Context, req transcribe.Request) (transcribe.Transcript, error) {
		if req.ChunkID != "c" || req.Codec != wire.CodecOpus || req.Model != "base" || !bytes.Equal(req.Audio, audio) {
			return transcribe.Transcript{}, errors.New("unexpected request")
		}
		return transcribe.Transcript{Language: "en", Text: "hello world", Confidence: 0.9, Segments: []transcribe.Segment{
			{StartMs: 0, EndMs: 500, Text: "hello", Confidence: 0.8, Speaker: "a"},
			{StartMs: 500, EndMs: 900, Text: "world", Confidence: 1},
		}}, nil
	})
	w := newWorker(t, s, newBucket(t, audio), e)
	ran, err := w.RunOnce(t.Context())
	if err != nil || !ran {
		t.Fatalf("ran %v, err %v", ran, err)
	}
	c := s.only(t)
	want := store.Result{EngineVersion: "1.0", Language: "en", Text: "hello world", Confidence: 0.9, Segments: []store.Segment{
		{StartMs: 0, EndMs: 500, Text: "hello", Confidence: 0.8, Speaker: "a"},
		{StartMs: 500, EndMs: 900, Text: "world", Confidence: 1},
	}}
	if c.kind != "complete" || c.result.EngineVersion != want.EngineVersion || c.result.Text != want.Text ||
		c.result.Language != want.Language || c.result.Confidence != want.Confidence ||
		len(c.result.Segments) != 2 || c.result.Segments[0] != want.Segments[0] || c.result.Segments[1] != want.Segments[1] {
		t.Fatalf("call = %+v", c)
	}
	if ran, err := w.RunOnce(t.Context()); ran || err != nil {
		t.Fatalf("second round: ran %v, err %v", ran, err)
	}
}

func TestRunOnceOutcomes(t *testing.T) {
	ok := func(context.Context, transcribe.Request) (transcribe.Transcript, error) {
		return transcribe.Transcript{Text: "x"}, nil
	}
	failing := func(err error) func(context.Context, transcribe.Request) (transcribe.Transcript, error) {
		return func(context.Context, transcribe.Request) (transcribe.Transcript, error) {
			return transcribe.Transcript{}, err
		}
	}
	tests := []struct {
		name     string
		job      store.Job
		run      func(context.Context, transcribe.Request) (transcribe.Transcript, error)
		audio    []byte
		bucket   func(b *faultyBucket)
		kind     string
		delay    time.Duration
		inReason string
	}{
		{name: "first failure backs off", job: job(1), run: failing(errBoom), kind: "retry", delay: time.Second, inReason: "boom"},
		{name: "second failure doubles", job: job(2), run: failing(errBoom), kind: "retry", delay: 2 * time.Second},
		{name: "last attempt fails", job: job(3), run: failing(errBoom), kind: "fail", inReason: "boom"},
		{name: "expired leases exhaust attempts", job: job(4), run: ok, kind: "fail", inReason: "lease expired"},
		{name: "permanent failure", job: job(1), run: failing(transcribe.ErrPermanent), kind: "fail"},
		{
			name: "unknown engine", run: ok, kind: "fail", inReason: "unknown engine",
			job: func() store.Job { j := job(1); j.EngineID = "server.gone"; return j }(),
		},
		{name: "missing audio", job: job(1), run: ok, audio: []byte{}, kind: "fail", inReason: "missing"},
		{
			name: "bucket error retries", job: job(1), run: ok, kind: "retry", delay: time.Second,
			bucket: func(b *faultyBucket) { b.getErr = errBoom },
		},
		{
			name: "read error retries", job: job(1), run: ok, kind: "retry", delay: time.Second,
			bucket: func(b *faultyBucket) { b.body = errReader{errBoom} },
		},
		{name: "oversized audio fails", job: job(1), run: ok, audio: make([]byte, wire.MaxChunkBytes+1), kind: "fail", inReason: "exceeds"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			audio := []byte("audio")
			if tt.audio != nil {
				audio = tt.audio
			}
			if len(audio) == 0 {
				audio = nil
			}
			b := newBucket(t, audio)
			if tt.bucket != nil {
				tt.bucket(b)
			}
			s := &fakeStore{claims: claimOnce(tt.job)}
			w := newWorker(t, s, b, newEngine(tt.run))
			if _, err := w.RunOnce(t.Context()); err != nil {
				t.Fatal(err)
			}
			c := s.only(t)
			if c.kind != tt.kind || c.delay != tt.delay || !strings.Contains(c.reason, tt.inReason) {
				t.Fatalf("call = %+v, want %s after %v containing %q", c, tt.kind, tt.delay, tt.inReason)
			}
		})
	}
}

func TestBackoffCaps(t *testing.T) {
	s := &fakeStore{}
	e := newEngine(func(context.Context, transcribe.Request) (transcribe.Transcript, error) {
		return transcribe.Transcript{}, errBoom
	})
	w, err := transcribe.NewWorker(transcribe.Config{Store: s, Bucket: newBucket(t, []byte("a")), ID: "w1", MaxAttempts: 100, BaseBackoff: time.Second, MaxBackoff: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Register(e); err != nil {
		t.Fatal(err)
	}
	for attempts, want := range map[int]time.Duration{1: time.Second, 3: 4 * time.Second, 4: 5 * time.Second, 60: 5 * time.Second} {
		s.calls = nil
		s.claimN = 0
		s.claims = claimOnce(job(attempts))
		if _, err := w.RunOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
		if c := s.only(t); c.delay != want {
			t.Errorf("attempt %d: delay %v, want %v", attempts, c.delay, want)
		}
	}
}

func TestRunOnceStoreErrors(t *testing.T) {
	ok := newEngine(func(context.Context, transcribe.Request) (transcribe.Transcript, error) {
		return transcribe.Transcript{}, nil
	})
	bad := newEngine(func(context.Context, transcribe.Request) (transcribe.Transcript, error) {
		return transcribe.Transcript{}, errBoom
	})
	perm := newEngine(func(context.Context, transcribe.Request) (transcribe.Transcript, error) {
		return transcribe.Transcript{}, transcribe.ErrPermanent
	})
	for name, e := range map[string]*fakeEngine{"complete": ok, "retry": bad, "fail": perm} {
		t.Run(name, func(t *testing.T) {
			s := &fakeStore{claims: claimOnce(job(1)), outErr: store.ErrLeaseLost}
			w := newWorker(t, s, newBucket(t, []byte("a")), e)
			if _, err := w.RunOnce(t.Context()); !errors.Is(err, store.ErrLeaseLost) {
				t.Fatalf("err = %v", err)
			}
		})
	}

	s := &fakeStore{claims: func(int, []string) ([]store.Job, error) { return nil, errBoom }}
	w := newWorker(t, s, newBucket(t, nil), ok)
	if ran, err := w.RunOnce(t.Context()); ran || !errors.Is(err, errBoom) {
		t.Fatalf("claim error: ran %v, err %v", ran, err)
	}
}

func TestRunOnceWithoutEngines(t *testing.T) {
	s := &fakeStore{}
	w := newWorker(t, s, newBucket(t, nil))
	if ran, err := w.RunOnce(t.Context()); ran || err != nil {
		t.Fatalf("ran %v, err %v", ran, err)
	}
	if s.claimN != 0 {
		t.Fatalf("claimed %d times without engines", s.claimN)
	}
}

// TestShutdownReleasesJob stops the worker mid-transcription and expects
// the job handed back for an immediate retry on a live context.
func TestShutdownReleasesJob(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s := &fakeStore{claims: claimOnce(job(1))}
	e := newEngine(func(ctx context.Context, _ transcribe.Request) (transcribe.Transcript, error) {
		cancel()
		<-ctx.Done()
		return transcribe.Transcript{}, ctx.Err()
	})
	w := newWorker(t, s, newBucket(t, []byte("a")), e)
	if _, err := w.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	c := s.only(t)
	if c.kind != "retry" || c.delay != 0 || s.ctxErr != nil {
		t.Fatalf("call = %+v, ctx err %v", c, s.ctxErr)
	}
}

func TestRun(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var reported []error
	s := &fakeStore{}
	s.claims = func(n int, _ []string) ([]store.Job, error) {
		switch n {
		case 1:
			return []store.Job{job(1)}, nil // processed; Run continues at once
		case 2:
			return nil, errBoom // reported; Run waits
		case 3:
			return nil, nil // idle; Run waits
		default:
			cancel()
			return nil, errBoom // not reported once ctx is done
		}
	}
	w, err := transcribe.NewWorker(transcribe.Config{
		Store: s, Bucket: newBucket(t, []byte("a")), ID: "w1", PollInterval: time.Millisecond,
		OnError: func(err error) { reported = append(reported, err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Register(newEngine(func(context.Context, transcribe.Request) (transcribe.Transcript, error) {
		return transcribe.Transcript{}, nil
	})); err != nil {
		t.Fatal(err)
	}
	w.Run(ctx)
	if len(reported) != 1 || !errors.Is(reported[0], errBoom) {
		t.Fatalf("reported = %v", reported)
	}
	if s.claimN != 4 || len(s.calls) != 1 || s.calls[0].kind != "complete" {
		t.Fatalf("claims %d, calls %+v", s.claimN, s.calls)
	}
}

func TestRunStopsWhileWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s := &fakeStore{claims: func(int, []string) ([]store.Job, error) { return nil, nil }}
	w, err := transcribe.NewWorker(transcribe.Config{Store: s, Bucket: newBucket(t, nil), ID: "w1", PollInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Register(newEngine(nil)); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()
	cancel()
	<-done
}

func TestNewWorkerValidation(t *testing.T) {
	b := newBucket(t, nil)
	full := transcribe.Config{Store: &fakeStore{}, Bucket: b, ID: "w"}
	for name, mutate := range map[string]func(*transcribe.Config){
		"store":    func(c *transcribe.Config) { c.Store = nil },
		"bucket":   func(c *transcribe.Config) { c.Bucket = nil },
		"id":       func(c *transcribe.Config) { c.ID = "" },
		"lease":    func(c *transcribe.Config) { c.Lease = -1 },
		"poll":     func(c *transcribe.Config) { c.PollInterval = -1 },
		"attempts": func(c *transcribe.Config) { c.MaxAttempts = -1 },
		"base":     func(c *transcribe.Config) { c.BaseBackoff = -1 },
		"max":      func(c *transcribe.Config) { c.MaxBackoff = -1 },
	} {
		cfg := full
		mutate(&cfg)
		if _, err := transcribe.NewWorker(cfg); !errors.Is(err, transcribe.ErrInvalidConfig) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestDefaults(t *testing.T) {
	s := &fakeStore{claims: claimOnce(job(1))}
	w, err := transcribe.NewWorker(transcribe.Config{Store: s, Bucket: newBucket(t, []byte("a")), ID: "w"})
	if err != nil {
		t.Fatal(err)
	}
	var deadline time.Time
	e := newEngine(func(ctx context.Context, _ transcribe.Request) (transcribe.Transcript, error) {
		deadline, _ = ctx.Deadline()
		return transcribe.Transcript{}, errBoom
	})
	if err := w.Register(e); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := w.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if c := s.only(t); c.delay != transcribe.DefaultBaseBackoff {
		t.Fatalf("delay = %v", c.delay)
	}
	if lease := deadline.Sub(start); lease < transcribe.DefaultLease-time.Minute || lease > transcribe.DefaultLease+time.Minute {
		t.Fatalf("attempt deadline %v from start", lease)
	}
}

func TestRegister(t *testing.T) {
	w := newWorker(t, &fakeStore{}, newBucket(t, nil))
	valid := newEngine(nil)
	for name, e := range map[string]*fakeEngine{
		"empty id":      {id: "", version: "1", priority: 300},
		"long id":       {id: strings.Repeat("a", 65), version: "1", priority: 300},
		"uppercase id":  {id: "Server", version: "1", priority: 300},
		"no version":    {id: "server.x", priority: 300},
		"device band":   {id: "server.x", version: "1", priority: 299},
		"above band":    {id: "server.x", version: "1", priority: 400},
		"duplicate arg": nil,
	} {
		engines := []transcribe.Engine{e}
		if e == nil {
			engines = []transcribe.Engine{valid, valid}
		}
		if err := w.Register(engines...); !errors.Is(err, transcribe.ErrInvalidEngine) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if err := w.Register(valid, &fakeEngine{id: "server.a-b_c.9", version: "2", priority: transcribe.PriorityServerMax}); err != nil {
		t.Fatal(err)
	}
	if err := w.Register(valid); !errors.Is(err, transcribe.ErrInvalidEngine) {
		t.Fatalf("re-register: %v", err)
	}
}

func TestSync(t *testing.T) {
	s := &fakeStore{}
	w := newWorker(t, s, newBucket(t, nil),
		&fakeEngine{id: "server.b", version: "1", priority: 310},
		&fakeEngine{id: "server.a", version: "1", priority: 300})
	if err := w.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []store.Engine{{ID: "server.a", Priority: 300}, {ID: "server.b", Priority: 310}}
	if len(s.synced) != 2 || s.synced[0] != want[0] || s.synced[1] != want[1] {
		t.Fatalf("synced = %+v", s.synced)
	}
	s.syncErr = errBoom
	if err := w.Sync(t.Context()); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestRetranscribe(t *testing.T) {
	s := &fakeStore{enqN: 7}
	w := newWorker(t, s, newBucket(t, nil), newEngine(nil))
	n, err := w.Retranscribe(t.Context(), "server.fake", "large", store.Filter{DeviceID: "d"})
	if err != nil || n != 7 || len(s.enqueued) != 1 || s.enqueued[0] != "server.fake/large" {
		t.Fatalf("n %d, err %v, enqueued %v", n, err, s.enqueued)
	}
	if _, err := w.Retranscribe(t.Context(), "server.other", "", store.Filter{}); !errors.Is(err, transcribe.ErrUnknownEngine) {
		t.Fatalf("unregistered: %v", err)
	}
	s.enqErr = store.ErrUnknownEngine
	if _, err := w.Retranscribe(t.Context(), "server.fake", "", store.Filter{}); !errors.Is(err, transcribe.ErrUnknownEngine) || !errors.Is(err, store.ErrUnknownEngine) {
		t.Fatalf("store unknown: %v", err)
	}
	s.enqErr = errBoom
	if _, err := w.Retranscribe(t.Context(), "server.fake", "", store.Filter{}); !errors.Is(err, errBoom) {
		t.Fatalf("store error: %v", err)
	}
}
