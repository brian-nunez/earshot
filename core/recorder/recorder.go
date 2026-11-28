package recorder

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/audio"
	"github.com/brian-nunez/earshot/core/chunker"
	"github.com/brian-nunez/earshot/core/domain"
	"github.com/brian-nunez/earshot/core/port"
	"github.com/brian-nunez/earshot/core/retention"
	"github.com/brian-nunez/earshot/core/transcribe"
)

// Defaults applied by New to zero Config fields.
const (
	DefaultChunkDuration = 30 * time.Second
	DefaultBatchSize     = 16
	DefaultBackoffBase   = 5 * time.Second
	DefaultBackoffMax    = 10 * time.Minute
)

// ErrConfig reports an invalid Config or missing dependency.
var ErrConfig = errors.New("recorder: invalid configuration")

// Config tunes a Recorder. Zero durations and sizes take the defaults.
type Config struct {
	DeviceID      string
	Format        domain.Format
	ChunkDuration time.Duration
	Retention     retention.Policy
	BatchSize     int
	BackoffBase   time.Duration
	BackoffMax    time.Duration
}

// Deps are the ports a Recorder drives. Every field is required.
type Deps struct {
	Clock    port.Clock
	Encoder  port.Encoder
	Spool    port.Spool
	Index    port.Index
	Uploader port.Uploader
	Events   port.Events
}

// neverDelay defers a job that must not run, such as an upload of a chunk
// captured with sharing off, far beyond any retention window.
const neverDelay = 100 * 365 * 24 * time.Hour

// MaxPendingChunks bounds the completed chunks a session holds while
// storage fails. Past it the oldest is dropped, its sequence number is
// skipped, and an error event reports the gap.
const MaxPendingChunks = 20

// pendingChunk is a completed chunk waiting to be stored.
type pendingChunk struct {
	pcm     []byte
	sharing bool
	startMs int64
}

// session is the state of the active recording.
type session struct {
	id      chunkid.SessionID
	seq     int
	chunker *chunker.Chunker
	// baseMs is the wall time of the first frame since the session started
	// or last resynced, and frames counts frames completed since then.
	// Chunk start times derive from both, so they never drift.
	baseMs int64
	frames int64
	// resync restarts the chunk clock at the next Push, after a pause.
	resync bool
	// private records that the buffered partial chunk holds audio captured
	// with sharing off. Such a chunk stays on the device even if sharing is
	// turned on before it completes.
	private bool
	// pending holds completed chunks that failed to store, oldest first.
	pending []pendingChunk
}

// Recorder turns pushed PCM into stored chunks and runs the upload,
// transcription, and retention jobs.
type Recorder struct {
	cfg  Config
	deps Deps

	mu           sync.Mutex
	sharing      bool
	transcribers map[domain.EngineID]port.Transcriber
	active       *session

	// tick keeps background rounds from overlapping.
	tick sync.Mutex
}

// New validates cfg and deps and returns a Recorder with sharing on.
func New(cfg Config, deps Deps) (*Recorder, error) {
	if deps.Clock == nil || deps.Encoder == nil || deps.Spool == nil || deps.Index == nil ||
		deps.Uploader == nil || deps.Events == nil {
		return nil, fmt.Errorf("%w: every dependency is required", ErrConfig)
	}
	if cfg.DeviceID == "" {
		return nil, fmt.Errorf("%w: device id is required", ErrConfig)
	}
	if err := cfg.Format.Validate(); err != nil {
		return nil, err
	}
	cfg.ChunkDuration = cmpOr(cfg.ChunkDuration, DefaultChunkDuration)
	cfg.Retention.Window = cmpOr(cfg.Retention.Window, retention.DefaultWindow)
	cfg.BatchSize = cmpOr(cfg.BatchSize, DefaultBatchSize)
	cfg.BackoffBase = cmpOr(cfg.BackoffBase, DefaultBackoffBase)
	cfg.BackoffMax = cmpOr(cfg.BackoffMax, DefaultBackoffMax)
	// The server rejects longer or larger chunks, and a rejected chunk is
	// kept and retried forever, so refuse the configuration up front.
	if cfg.ChunkDuration.Milliseconds() > ingest.MaxDurationMs || cfg.Format.BytesFor(cfg.ChunkDuration) > ingest.MaxChunkBytes-audio.HeaderSize {
		return nil, fmt.Errorf("%w: %s chunks exceed the server's limits", ErrConfig, cfg.ChunkDuration)
	}
	return &Recorder{
		cfg:          cfg,
		deps:         deps,
		sharing:      true,
		transcribers: map[domain.EngineID]port.Transcriber{},
	}, nil
}

// cmpOr returns v, or def when v is not positive.
func cmpOr[T int | time.Duration](v, def T) T {
	if v > 0 {
		return v
	}
	return def
}

// RegisterTranscriber records t's engine in the index and makes it
// available to transcription jobs. A later registration with the same
// engine ID replaces the earlier one.
func (r *Recorder) RegisterTranscriber(ctx context.Context, t port.Transcriber) error {
	if err := r.deps.Index.RegisterEngine(ctx, t.Engine()); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.transcribers[t.Engine().ID] = t
	return nil
}

// SetSharing sets data sharing for audio captured from now on. A chunk is
// shared only if sharing was on for all of its audio, so turning sharing on
// mid-chunk keeps the current chunk on the device. Stored chunks keep the
// setting they were captured with.
func (r *Recorder) SetSharing(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sharing = on
	if !on && r.active != nil {
		r.active.private = true
	}
}

// Start begins a session with the given ID.
func (r *Recorder) Start(ctx context.Context, id chunkid.SessionID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active != nil {
		return domain.ErrAlreadyRecording
	}
	ch, err := chunker.New(r.cfg.Format, r.cfg.ChunkDuration)
	if err != nil {
		return err
	}
	now := r.deps.Clock.Now().UnixMilli()
	s := domain.Session{
		ID:          id,
		DeviceID:    r.cfg.DeviceID,
		StartedAtMs: now,
		Format:      r.cfg.Format,
		Codec:       r.deps.Encoder.Codec(),
	}
	if err := r.deps.Index.CreateSession(ctx, s); err != nil {
		return err
	}
	r.active = &session{id: id, chunker: ch, baseMs: now, private: !r.sharing}
	return nil
}

// Push appends PCM to the active session and stores every chunk it
// completes. When storage fails, completed chunks stay in the session and
// are stored by the next Push, Pause, or Stop, so no audio is lost and no
// timestamp shifts.
func (r *Recorder) Push(ctx context.Context, pcm []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		return domain.ErrNotRecording
	}
	s := r.active
	if s.resync {
		s.resync = false
		s.baseMs = r.deps.Clock.Now().UnixMilli()
		s.frames = 0
	}
	for _, pcm := range s.chunker.Push(pcm) {
		r.complete(pcm)
	}
	return r.drain(ctx)
}

// Pause stores the partial chunk, for an audio interruption such as a
// phone call. The next Push after a pause starts a new chunk at the time it
// arrives, so chunk timestamps skip the interruption.
func (r *Recorder) Pause(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		return domain.ErrNotRecording
	}
	r.active.resync = true
	return r.flush(ctx)
}

// Stop stores the partial chunk and ends the session. When storage fails,
// the session stays active so Stop can be retried without losing audio.
func (r *Recorder) Stop(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		return domain.ErrNotRecording
	}
	if err := r.flush(ctx); err != nil {
		return err
	}
	id := r.active.id
	r.active = nil
	return r.deps.Index.EndSession(ctx, id, r.deps.Clock.Now().UnixMilli())
}

// flush completes the buffered partial chunk, if any, and stores every
// pending chunk. r.mu must be held.
func (r *Recorder) flush(ctx context.Context) error {
	if pcm := r.active.chunker.Flush(r.cfg.Format); pcm != nil {
		r.complete(pcm)
	}
	return r.drain(ctx)
}

// complete queues one completed chunk with its start time and sharing
// setting. r.mu must be held.
func (r *Recorder) complete(pcm []byte) {
	s := r.active
	frames := int64(len(pcm) / r.cfg.Format.FrameBytes())
	rate := int64(r.cfg.Format.SampleRate)
	s.pending = append(s.pending, pendingChunk{
		pcm:     pcm,
		sharing: r.sharing && !s.private,
		startMs: s.baseMs + s.frames*1000/rate,
	})
	s.frames += frames
	s.private = !r.sharing
	if len(s.pending) > MaxPendingChunks {
		dropped := s.pending[0]
		s.pending = s.pending[1:]
		s.seq++
		r.emit(domain.EventError, "", fmt.Sprintf("dropped the chunk starting at %d after repeated storage failures", dropped.startMs))
	}
}

// drain stores pending chunks in order and stops at the first failure,
// keeping that chunk and the rest. r.mu must be held.
func (r *Recorder) drain(ctx context.Context) error {
	s := r.active
	for len(s.pending) > 0 {
		if err := r.store(ctx, s.pending[0]); err != nil {
			return err
		}
		s.pending = s.pending[1:]
	}
	return nil
}

// store encodes, spools, and indexes one chunk. r.mu must be held.
func (r *Recorder) store(ctx context.Context, p pendingChunk) error {
	s := r.active
	id, err := chunkid.New(s.id, s.seq)
	if err != nil {
		return err
	}
	pcm := p.pcm
	encoded, err := r.deps.Encoder.Encode(pcm, r.cfg.Format)
	if err != nil {
		return err
	}
	c := domain.Chunk{
		ID:          id,
		StartedAtMs: p.startMs,
		DurationMs:  r.cfg.Format.DurationMs(len(pcm)),
		Size:        int64(len(encoded)),
		SHA256:      sha256.Sum256(encoded),
		Codec:       r.deps.Encoder.Codec(),
		Sharing:     p.sharing,
		State:       domain.StateRecorded,
	}
	plan := transcribe.Plan(r.engines(), p.sharing)
	if err := r.deps.Spool.Write(c.AudioName(), encoded); err != nil {
		return err
	}
	if len(plan) > 0 && c.TranscriptionName() != c.AudioName() {
		if err := r.deps.Spool.Write(c.TranscriptionName(), audio.Wrap(pcm, r.cfg.Format)); err != nil {
			return err
		}
	}
	if err := r.deps.Index.AddChunk(ctx, c, plan); err != nil {
		return err
	}
	s.seq++
	r.emit(domain.EventChunkSaved, c.ID.String(), "")
	return nil
}

// engines lists the registered engines. r.mu must be held.
func (r *Recorder) engines() []domain.Engine {
	out := make([]domain.Engine, 0, len(r.transcribers))
	for _, t := range r.transcribers {
		out = append(out, t.Engine())
	}
	slices.SortFunc(out, transcribe.Compare)
	return out
}

// transcriber returns the registered transcriber for id.
func (r *Recorder) transcriber(id domain.EngineID) (port.Transcriber, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.transcribers[id]
	return t, ok
}

// backoff returns the delay before attempt number attempts, doubling from
// BackoffBase up to BackoffMax.
func (r *Recorder) backoff(attempts int) time.Duration {
	d := r.cfg.BackoffBase
	for i := 1; i < attempts && d < r.cfg.BackoffMax; i++ {
		d *= 2
	}
	return min(d, r.cfg.BackoffMax)
}

// SyncOnce uploads the chunks that are due and returns how many the server
// acked. A failed upload is retried later with exponential backoff.
func (r *Recorder) SyncOnce(ctx context.Context) (int, error) {
	now := r.deps.Clock.Now()
	jobs, err := r.deps.Index.DueUploads(ctx, now.UnixMilli(), r.cfg.BatchSize)
	if err != nil {
		return 0, err
	}
	acked := 0
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return acked, err
		}
		c := job.Chunk
		// A chunk captured with sharing off never leaves the device, even
		// if an index hands it out by mistake.
		if !c.Sharing {
			if err := r.deps.Index.DeferUpload(ctx, c.ID, now.Add(neverDelay).UnixMilli(), "sharing was off"); err != nil {
				return acked, err
			}
			continue
		}
		if err := r.upload(ctx, c); err != nil {
			retry := now.Add(r.backoff(job.Attempts + 1)).UnixMilli()
			if err := r.deps.Index.DeferUpload(ctx, c.ID, retry, err.Error()); err != nil {
				return acked, err
			}
			r.emit(domain.EventError, c.ID.String(), err.Error())
			continue
		}
		if err := r.deps.Index.MarkUploaded(ctx, c.ID, r.deps.Clock.Now().UnixMilli()); err != nil {
			return acked, err
		}
		acked++
		r.emit(domain.EventChunkUploaded, c.ID.String(), "")
	}
	return acked, nil
}

// upload reads one chunk from the spool and sends it.
func (r *Recorder) upload(ctx context.Context, c domain.Chunk) error {
	data, err := r.deps.Spool.Read(c.AudioName())
	if err != nil {
		return err
	}
	return r.deps.Uploader.Upload(ctx, r.cfg.DeviceID, c, data)
}

// TranscribeOnce runs the transcription jobs that are due and returns how
// many transcripts it saved.
func (r *Recorder) TranscribeOnce(ctx context.Context) (int, error) {
	now := r.deps.Clock.Now()
	jobs, err := r.deps.Index.PendingTranscripts(ctx, now.UnixMilli(), r.cfg.BatchSize)
	if err != nil {
		return 0, err
	}
	saved := 0
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return saved, err
		}
		t, err := r.transcribeJob(ctx, job)
		if err != nil {
			retry := now.Add(r.backoff(job.Attempts + 1)).UnixMilli()
			if err := r.deps.Index.DeferTranscript(ctx, job.Chunk.ID, job.Engine, retry, err.Error()); err != nil {
				return saved, err
			}
			r.emit(domain.EventError, job.Chunk.ID.String(), err.Error())
			continue
		}
		if err := r.deps.Index.SaveTranscript(ctx, t, r.deps.Clock.Now().UnixMilli()); err != nil {
			return saved, err
		}
		saved++
		r.emit(domain.EventTranscriptSaved, job.Chunk.ID.String(), string(job.Engine))
	}
	return saved, nil
}

// transcribeJob runs one transcription job and stamps the result with the
// job's chunk and engine.
func (r *Recorder) transcribeJob(ctx context.Context, job domain.TranscriptJob) (domain.Transcript, error) {
	t, ok := r.transcriber(job.Engine)
	if !ok {
		return domain.Transcript{}, fmt.Errorf("%w: %s", domain.ErrUnknownEngine, job.Engine)
	}
	wav, err := r.deps.Spool.Read(job.Chunk.TranscriptionName())
	if err != nil {
		return domain.Transcript{}, err
	}
	out, err := t.Transcribe(ctx, job.Chunk, wav)
	if err != nil {
		return domain.Transcript{}, err
	}
	out.ChunkID = job.Chunk.ID
	out.Engine = job.Engine
	return out, nil
}

// SweepOnce deletes the chunks the retention policy allows and returns how
// many it deleted.
func (r *Recorder) SweepOnce(ctx context.Context) (int, error) {
	now := r.deps.Clock.Now()
	candidates, err := r.deps.Index.RetentionCandidates(ctx, r.cfg.Retention.Cutoff(now), r.cfg.BatchSize)
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, c := range candidates {
		if !r.cfg.Retention.Deletable(c, now) {
			continue
		}
		if err := r.deps.Spool.Remove(c.AudioName()); err != nil {
			return deleted, err
		}
		if c.TranscriptionName() != c.AudioName() {
			if err := r.deps.Spool.Remove(c.TranscriptionName()); err != nil {
				return deleted, err
			}
		}
		if err := r.deps.Index.DeleteChunk(ctx, c.ID); err != nil {
			return deleted, err
		}
		deleted++
		r.emit(domain.EventChunkDeleted, c.ID.String(), "")
	}
	return deleted, nil
}

// Search returns segments matching query from each chunk's preferred
// transcript.
func (r *Recorder) Search(ctx context.Context, query string, limit int) ([]domain.Hit, error) {
	return r.deps.Index.Search(ctx, query, limit)
}

// Tick runs one round of the background jobs and reports their errors as
// events. A Tick that starts while another is running returns at once, so
// rounds never overlap. The caller schedules Tick; the core keeps no timers.
func (r *Recorder) Tick(ctx context.Context) {
	if !r.tick.TryLock() {
		return
	}
	defer r.tick.Unlock()
	for _, job := range []func(context.Context) (int, error){r.SyncOnce, r.TranscribeOnce, r.SweepOnce} {
		if _, err := job(ctx); err != nil && ctx.Err() == nil {
			r.emit(domain.EventError, "", err.Error())
		}
	}
}

// emit sends an event stamped with the current time.
func (r *Recorder) emit(kind domain.EventKind, chunkID, message string) {
	r.deps.Events.Emit(domain.Event{Kind: kind, ChunkID: chunkID, Message: message, AtMs: r.deps.Clock.Now().UnixMilli()})
}
