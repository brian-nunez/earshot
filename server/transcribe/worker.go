package transcribe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brian-nunez/bkit/objex"

	wire "github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/server/store"
)

// Worker defaults, used when a Config field is zero.
const (
	DefaultLease        = 5 * time.Minute
	DefaultPollInterval = 2 * time.Second
	DefaultMaxAttempts  = 5
	DefaultBaseBackoff  = 10 * time.Second
	DefaultMaxBackoff   = 30 * time.Minute
)

// releaseTimeout bounds handing a job back when the worker stops.
const releaseTimeout = 5 * time.Second

// Store holds transcription jobs and transcripts. *store.Store implements
// it.
type Store interface {
	// SyncServerEngines records the server's engines and disables others.
	SyncServerEngines(ctx context.Context, engines []store.Engine) error
	// ClaimJobs claims up to limit due jobs for the engines.
	ClaimJobs(ctx context.Context, worker string, engines []string, lease time.Duration, limit int) ([]store.Job, error)
	// CompleteJob saves a job's transcript and marks it done.
	CompleteJob(ctx context.Context, j store.Job, r store.Result) error
	// RetryJob schedules a job's next attempt after delay.
	RetryJob(ctx context.Context, j store.Job, delay time.Duration, reason string) error
	// FailJob marks a job failed for good.
	FailJob(ctx context.Context, j store.Job, reason string) error
	// EnqueueJobs schedules jobs for the chunks a filter selects.
	EnqueueJobs(ctx context.Context, engineID, model string, f store.Filter) (int64, error)
}

// Config configures a Worker. Store, Bucket, and ID are required; zero
// durations and counts take the defaults.
type Config struct {
	// Store holds jobs and transcripts.
	Store Store
	// Bucket holds chunk audio.
	Bucket objex.Bucket
	// ID names the worker in job leases. It must be unique among running
	// workers, such as host name and process ID.
	ID string
	// Lease is how long a claimed job stays reserved, and the time limit
	// for one attempt.
	Lease time.Duration
	// PollInterval is how long Run waits after finding no due job.
	PollInterval time.Duration
	// MaxAttempts is how many claims a job gets before it fails.
	MaxAttempts int
	// BaseBackoff is the delay after a job's first failed attempt. Each
	// later failure doubles it, up to MaxBackoff.
	BaseBackoff time.Duration
	// MaxBackoff caps the retry delay.
	MaxBackoff time.Duration
	// OnError, when set, receives failures that Run continues past, such as
	// an unreachable database.
	OnError func(error)
}

// Worker claims and runs transcription jobs. Create one with NewWorker.
type Worker struct {
	cfg Config

	mu      sync.RWMutex
	engines map[string]Engine
}

// NewWorker returns a Worker with no engines. It fails with
// ErrInvalidConfig when a required field is missing or a value is
// negative.
func NewWorker(cfg Config) (*Worker, error) {
	switch {
	case cfg.Store == nil:
		return nil, fmt.Errorf("%w: no store", ErrInvalidConfig)
	case cfg.Bucket == nil:
		return nil, fmt.Errorf("%w: no bucket", ErrInvalidConfig)
	case cfg.ID == "":
		return nil, fmt.Errorf("%w: no worker id", ErrInvalidConfig)
	case cfg.Lease < 0 || cfg.PollInterval < 0 || cfg.MaxAttempts < 0 || cfg.BaseBackoff < 0 || cfg.MaxBackoff < 0:
		return nil, fmt.Errorf("%w: negative duration or count", ErrInvalidConfig)
	}
	cfg.Lease = orDefault(cfg.Lease, DefaultLease)
	cfg.PollInterval = orDefault(cfg.PollInterval, DefaultPollInterval)
	cfg.MaxAttempts = orDefault(cfg.MaxAttempts, DefaultMaxAttempts)
	cfg.BaseBackoff = orDefault(cfg.BaseBackoff, DefaultBaseBackoff)
	cfg.MaxBackoff = max(orDefault(cfg.MaxBackoff, DefaultMaxBackoff), cfg.BaseBackoff)
	return &Worker{cfg: cfg, engines: map[string]Engine{}}, nil
}

// orDefault returns v, or def when v is zero.
func orDefault[T time.Duration | int](v, def T) T {
	if v == 0 {
		return def
	}
	return v
}

// Register adds engines to the worker. It fails with ErrInvalidEngine,
// registering none of them, when an engine is invalid or its ID is already
// registered.
func (w *Worker) Register(engines ...Engine) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	seen := map[string]bool{}
	for _, e := range engines {
		if err := validateEngine(e); err != nil {
			return err
		}
		if _, dup := w.engines[e.ID()]; dup || seen[e.ID()] {
			return fmt.Errorf("%w: %q is registered twice", ErrInvalidEngine, e.ID())
		}
		seen[e.ID()] = true
	}
	for _, e := range engines {
		w.engines[e.ID()] = e
	}
	return nil
}

// engineIDs returns the registered engine IDs in sorted order.
func (w *Worker) engineIDs() []string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	ids := make([]string, 0, len(w.engines))
	for id := range w.engines {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// engine returns the registered engine with id.
func (w *Worker) engine(id string) (Engine, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	e, ok := w.engines[id]
	return e, ok
}

// Sync records the registered engines in the store as the enabled server
// engines, so new chunks get jobs for exactly these engines. Call it after
// Register and before serving uploads.
func (w *Worker) Sync(ctx context.Context) error {
	w.mu.RLock()
	engines := make([]store.Engine, 0, len(w.engines))
	for id, e := range w.engines {
		engines = append(engines, store.Engine{ID: id, Priority: e.Priority()})
	}
	w.mu.RUnlock()
	slices.SortFunc(engines, func(a, b store.Engine) int { return strings.Compare(a.ID, b.ID) })
	if err := w.cfg.Store.SyncServerEngines(ctx, engines); err != nil {
		return fmt.Errorf("transcribe: sync engines: %w", err)
	}
	return nil
}

// Retranscribe enqueues a job for engineID and model on every stored chunk
// f selects, including chunks the engine already transcribed, and returns
// how many jobs it scheduled. Workers run them asynchronously. It fails
// with ErrUnknownEngine when engineID is not registered with this worker.
func (w *Worker) Retranscribe(ctx context.Context, engineID, model string, f store.Filter) (int64, error) {
	if _, ok := w.engine(engineID); !ok {
		return 0, fmt.Errorf("%w: %q", ErrUnknownEngine, engineID)
	}
	n, err := w.cfg.Store.EnqueueJobs(ctx, engineID, model, f)
	if errors.Is(err, store.ErrUnknownEngine) {
		return 0, fmt.Errorf("%w: %w", ErrUnknownEngine, err)
	}
	if err != nil {
		return 0, fmt.Errorf("transcribe: retranscribe: %w", err)
	}
	return n, nil
}

// Run processes jobs until ctx is done. Failures that stop one round, such
// as an unreachable database, go to Config.OnError, and Run tries again
// after the poll interval.
func (w *Worker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		ran, err := w.RunOnce(ctx)
		if err != nil && ctx.Err() == nil && w.cfg.OnError != nil {
			w.cfg.OnError(err)
		}
		if ran && err == nil {
			continue
		}
		t := time.NewTimer(w.cfg.PollInterval)
		select {
		case <-ctx.Done():
			t.Stop()
		case <-t.C:
		}
	}
}

// RunOnce claims one due job and processes it. It reports whether it found
// a job, and returns an error when the store fails.
func (w *Worker) RunOnce(ctx context.Context) (bool, error) {
	ids := w.engineIDs()
	if len(ids) == 0 {
		return false, nil
	}
	jobs, err := w.cfg.Store.ClaimJobs(ctx, w.cfg.ID, ids, w.cfg.Lease, 1)
	if err != nil {
		return false, fmt.Errorf("transcribe: claim: %w", err)
	}
	var errs []error
	for _, j := range jobs {
		errs = append(errs, w.process(ctx, j))
	}
	return len(jobs) > 0, errors.Join(errs...)
}

// process runs one claimed job and records its outcome.
func (w *Worker) process(ctx context.Context, j store.Job) error {
	e, ok := w.engine(j.EngineID)
	if !ok {
		return w.fail(ctx, j, fmt.Errorf("%w: %q", ErrUnknownEngine, j.EngineID))
	}
	if j.Attempts > w.cfg.MaxAttempts {
		return w.fail(ctx, j, fmt.Errorf("lease expired on all %d attempts", w.cfg.MaxAttempts))
	}
	// Finish inside the lease, which started at claim time, with room left
	// to record the result before another worker may reclaim the job.
	jctx, cancel := context.WithTimeout(ctx, w.cfg.Lease-w.cfg.Lease/10)
	defer cancel()
	t, err := w.attempt(jctx, e, j)
	if err != nil {
		if ctx.Err() != nil {
			// The worker is stopping. Hand the job back so another worker
			// can take it now instead of after the lease expires.
			rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
			defer rcancel()
			return w.retry(rctx, j, 0, ctx.Err())
		}
		if errors.Is(err, ErrPermanent) || j.Attempts >= w.cfg.MaxAttempts {
			return w.fail(ctx, j, err)
		}
		return w.retry(ctx, j, w.backoff(j.Attempts), err)
	}
	r := store.Result{
		EngineVersion: e.Version(),
		Language:      t.Language,
		Text:          t.Text,
		Confidence:    t.Confidence,
		Segments:      make([]store.Segment, len(t.Segments)),
	}
	for i, s := range t.Segments {
		r.Segments[i] = store.Segment{StartMs: s.StartMs, EndMs: s.EndMs, Text: s.Text, Confidence: s.Confidence, Speaker: s.Speaker}
	}
	if err := w.cfg.Store.CompleteJob(ctx, j, r); err != nil {
		return fmt.Errorf("transcribe: complete job %d: %w", j.ID, err)
	}
	return nil
}

// attempt reads j's audio and runs e on it.
func (w *Worker) attempt(ctx context.Context, e Engine, j store.Job) (Transcript, error) {
	obj, err := w.cfg.Bucket.Get(ctx, j.ObjectKey)
	if errors.Is(err, objex.ErrNotFound) {
		return Transcript{}, fmt.Errorf("%w: audio %q is missing", ErrPermanent, j.ObjectKey)
	}
	if err != nil {
		return Transcript{}, fmt.Errorf("read audio: %w", err)
	}
	defer obj.Close()
	audio, err := io.ReadAll(io.LimitReader(obj, wire.MaxChunkBytes+1))
	if err != nil {
		return Transcript{}, fmt.Errorf("read audio: %w", err)
	}
	if len(audio) > wire.MaxChunkBytes {
		return Transcript{}, fmt.Errorf("%w: audio %q exceeds %d bytes", ErrPermanent, j.ObjectKey, wire.MaxChunkBytes)
	}
	t, err := e.Transcribe(ctx, Request{ChunkID: j.ChunkID, Codec: wire.Codec(j.Codec), Model: j.Model, Audio: audio})
	if err != nil {
		return Transcript{}, fmt.Errorf("engine %s: %w", e.ID(), err)
	}
	return t, nil
}

// retry schedules j's next attempt.
func (w *Worker) retry(ctx context.Context, j store.Job, delay time.Duration, cause error) error {
	if err := w.cfg.Store.RetryJob(ctx, j, delay, cause.Error()); err != nil {
		return fmt.Errorf("transcribe: retry job %d: %w", j.ID, err)
	}
	return nil
}

// fail marks j failed for good.
func (w *Worker) fail(ctx context.Context, j store.Job, cause error) error {
	if err := w.cfg.Store.FailJob(ctx, j, cause.Error()); err != nil {
		return fmt.Errorf("transcribe: fail job %d: %w", j.ID, err)
	}
	return nil
}

// backoff returns the delay after failed attempt n, counting from 1.
func (w *Worker) backoff(n int) time.Duration {
	d := w.cfg.BaseBackoff
	for i := 1; i < n && d < w.cfg.MaxBackoff; i++ {
		d *= 2
	}
	return min(d, w.cfg.MaxBackoff)
}
