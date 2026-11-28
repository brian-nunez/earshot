package store

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brian-nunez/bkit/rdb"
)

// migrationFiles holds the schema migrations.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrationTable records which migrations ran.
const migrationTable = "earshot_migrations"

// maxReasonBytes bounds the failure text stored on a job.
const maxReasonBytes = 1024

// Sentinel errors. Match them with errors.Is.
var (
	// ErrNotFound reports a missing chunk or transcript.
	ErrNotFound = errors.New("store: not found")
	// ErrConflict reports a chunk whose ID is stored with different content.
	ErrConflict = errors.New("store: chunk conflicts with the stored chunk")
	// ErrLeaseLost reports a job that is no longer running under the
	// worker's lease, because the lease expired and another worker claimed
	// it or the job already finished.
	ErrLeaseLost = errors.New("store: job lease lost")
	// ErrUnknownEngine reports an engine ID with no registered engine.
	ErrUnknownEngine = errors.New("store: unknown transcription engine")
)

// Status is a transcription job's state.
type Status string

// Job states.
const (
	// StatusPending means the job waits for its next attempt.
	StatusPending Status = "pending"
	// StatusRunning means a worker holds the job's lease.
	StatusRunning Status = "running"
	// StatusDone means the job saved a transcript.
	StatusDone Status = "done"
	// StatusFailed means the job ran out of attempts or cannot succeed.
	StatusFailed Status = "failed"
)

// Engine is a server transcription engine as the store records it.
type Engine struct {
	// ID names the engine, such as "server.whisper".
	ID string
	// Priority ranks the engine's transcripts. A lower value wins.
	Priority int
}

// Chunk is one uploaded chunk of audio.
type Chunk struct {
	ID          string    `db:"id"`
	SessionID   string    `db:"session_id"`
	Seq         int       `db:"seq"`
	DeviceID    string    `db:"device_id"`
	StartedAtMs int64     `db:"started_at_ms"`
	DurationMs  int64     `db:"duration_ms"`
	Codec       string    `db:"codec"`
	ByteSize    int64     `db:"byte_size"`
	SHA256      []byte    `db:"sha256"`
	Bucket      string    `db:"bucket"`
	ObjectKey   string    `db:"object_key"`
	ReceivedAt  time.Time `db:"received_at"`
}

// Job is a claimed transcription job with the location of its audio.
type Job struct {
	ID       int64  `db:"id"`
	ChunkID  string `db:"chunk_id"`
	EngineID string `db:"engine_id"`
	Model    string `db:"model"`
	// Attempts counts claims, including the current one. It fences the
	// lease: completing or releasing a job requires the attempt it was
	// claimed with, so a worker cannot finish a job that was reclaimed.
	Attempts  int    `db:"attempts"`
	LockedBy  string `db:"locked_by"`
	Codec     string `db:"codec"`
	Bucket    string `db:"bucket"`
	ObjectKey string `db:"object_key"`
}

// Segment is a timed span of transcript text. Offsets are relative to the
// chunk start.
type Segment struct {
	StartMs    int64   `db:"start_ms"`
	EndMs      int64   `db:"end_ms"`
	Text       string  `db:"text"`
	Confidence float64 `db:"confidence"`
	Speaker    string  `db:"speaker"`
}

// Result is an engine's output for one job.
type Result struct {
	EngineVersion string
	Language      string
	Text          string
	Confidence    float64
	Segments      []Segment
}

// Transcript is one stored transcript of a chunk.
type Transcript struct {
	ID            int64     `db:"id"`
	ChunkID       string    `db:"chunk_id"`
	EngineID      string    `db:"engine_id"`
	EngineVersion string    `db:"engine_version"`
	Model         string    `db:"model"`
	Language      string    `db:"language"`
	Text          string    `db:"text"`
	Confidence    float64   `db:"confidence"`
	Priority      int       `db:"priority"`
	CreatedAt     time.Time `db:"created_at"`
	Segments      []Segment `db:"-"`
}

// Filter selects chunks. Zero fields match every chunk.
type Filter struct {
	// DeviceID selects one device's chunks.
	DeviceID string
	// SessionID selects one session's chunks.
	SessionID string
	// StartedFromMs selects chunks that started at or after it.
	StartedFromMs int64
	// StartedBeforeMs, when positive, selects chunks that started before it.
	StartedBeforeMs int64
}

// Store records server state in Postgres. Create one with New.
type Store struct {
	db *rdb.DB
}

// New returns a Store over db, which must be a Postgres database.
func New(db *rdb.DB) *Store {
	return &Store{db: db}
}

// Migrate applies the schema migrations that have not run yet.
func (s *Store) Migrate(ctx context.Context) error {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("store: migrations: %w", err)
	}
	if _, err := s.db.Migrate(ctx, sub, rdb.MigrationTable(migrationTable)); err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	return nil
}

// SyncServerEngines records engines as the enabled server engines and
// disables every other server engine, so new chunks get jobs only for the
// engines this server runs. An engine's stored config is kept.
func (s *Store) SyncServerEngines(ctx context.Context, engines []Engine) error {
	ids := make([]string, 0, len(engines))
	return s.db.Tx(ctx, func(tx *rdb.Tx) error {
		for _, e := range engines {
			ids = append(ids, e.ID)
			if _, err := tx.Exec(ctx, `
				INSERT INTO transcription_engines (id, location, priority, enabled)
				VALUES (?, 'server', ?, true)
				ON CONFLICT (id) DO UPDATE
				SET location = EXCLUDED.location, priority = EXCLUDED.priority, enabled = true`,
				e.ID, e.Priority); err != nil {
				return fmt.Errorf("store: register engine %q: %w", e.ID, err)
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE transcription_engines SET enabled = false
			WHERE location = 'server' AND NOT (id = ANY(?))`, ids); err != nil {
			return fmt.Errorf("store: disable engines: %w", err)
		}
		return nil
	})
}

// chunkColumns lists the columns a Chunk scans.
const chunkColumns = `id, session_id, seq, device_id, started_at_ms, duration_ms, codec,
	byte_size, sha256, bucket, object_key, received_at`

// Chunk returns the chunk with id, or an error matching ErrNotFound.
func (s *Store) Chunk(ctx context.Context, id string) (Chunk, error) {
	return chunk(ctx, s.db, id)
}

// chunk reads one chunk through q.
func chunk(ctx context.Context, q rdb.Querier, id string) (Chunk, error) {
	c, err := rdb.One[Chunk](ctx, q, `SELECT `+chunkColumns+` FROM chunks WHERE id = ?`, id)
	if errors.Is(err, rdb.ErrNotFound) {
		return Chunk{}, fmt.Errorf("%w: chunk %q", ErrNotFound, id)
	}
	if err != nil {
		return Chunk{}, fmt.Errorf("store: read chunk %q: %w", id, err)
	}
	return c, nil
}

// RecordChunk stores c, records its device, and enqueues a job for every
// enabled server engine. It reports true when it stored c and false when a
// chunk with the same ID and SHA-256 was already stored. A stored chunk with
// the same ID or position and different content fails with ErrConflict.
// ReceivedAt is set by the database.
func (s *Store) RecordChunk(ctx context.Context, c Chunk) (bool, error) {
	created := false
	err := s.db.Tx(ctx, func(tx *rdb.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO devices (id) VALUES (?)
			ON CONFLICT (id) DO UPDATE SET last_seen_at = now()`, c.DeviceID); err != nil {
			return fmt.Errorf("store: record device: %w", err)
		}
		res, err := tx.Exec(ctx, `
			INSERT INTO chunks (id, session_id, seq, device_id, started_at_ms, duration_ms,
				codec, byte_size, sha256, bucket, object_key)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT DO NOTHING`,
			c.ID, c.SessionID, c.Seq, c.DeviceID, c.StartedAtMs, c.DurationMs,
			c.Codec, c.ByteSize, c.SHA256, c.Bucket, c.ObjectKey)
		if err != nil {
			return fmt.Errorf("store: insert chunk: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("store: insert chunk: %w", err)
		}
		if n == 0 {
			prev, err := chunk(ctx, tx, c.ID)
			if errors.Is(err, ErrNotFound) {
				return fmt.Errorf("%w: session %q seq %d holds another chunk", ErrConflict, c.SessionID, c.Seq)
			}
			if err != nil {
				return err
			}
			if !bytes.Equal(prev.SHA256, c.SHA256) {
				return fmt.Errorf("%w: chunk %q", ErrConflict, c.ID)
			}
			return nil
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO transcription_jobs (chunk_id, engine_id, model)
			SELECT ?, id, COALESCE(config->>'model', '')
			FROM transcription_engines
			WHERE enabled AND location = 'server'
			ON CONFLICT DO NOTHING`, c.ID); err != nil {
			return fmt.Errorf("store: enqueue jobs: %w", err)
		}
		created = true
		return nil
	})
	return created, err
}

// ClaimJobs claims up to limit due jobs for the engines, under a lease
// held by worker for the lease duration. A job is due when it is pending
// and its next attempt time has passed, or when it is running under an
// expired lease. Each claim counts as an attempt.
func (s *Store) ClaimJobs(ctx context.Context, worker string, engines []string, lease time.Duration, limit int) ([]Job, error) {
	if len(engines) == 0 || limit <= 0 {
		return []Job{}, nil
	}
	jobs, err := rdb.All[Job](ctx, s.db, `
		WITH due AS (
			SELECT id FROM transcription_jobs
			WHERE engine_id = ANY(?)
			  AND ((status = 'pending' AND next_attempt_at <= now())
			    OR (status = 'running' AND locked_until < now()))
			ORDER BY next_attempt_at, id
			LIMIT ?
			FOR UPDATE SKIP LOCKED
		)
		UPDATE transcription_jobs AS j
		SET status = 'running', attempts = j.attempts + 1, locked_by = ?,
		    locked_until = now() + make_interval(secs => ?), updated_at = now()
		FROM due, chunks AS c
		WHERE j.id = due.id AND c.id = j.chunk_id
		RETURNING j.id, j.chunk_id, j.engine_id, j.model, j.attempts, j.locked_by,
		          c.codec, c.bucket, c.object_key`,
		engines, limit, worker, lease.Seconds())
	if err != nil {
		return nil, fmt.Errorf("store: claim jobs: %w", err)
	}
	return jobs, nil
}

// CompleteJob saves r as the transcript for j's chunk, engine, and model,
// replacing an earlier transcript from the same engine version, and marks
// j done. It fails with ErrLeaseLost when j is no longer running under its
// lease.
func (s *Store) CompleteJob(ctx context.Context, j Job, r Result) error {
	return s.db.Tx(ctx, func(tx *rdb.Tx) error {
		res, err := tx.Exec(ctx, `
			UPDATE transcription_jobs
			SET status = 'done', locked_by = NULL, locked_until = NULL, last_error = '', updated_at = now()
			WHERE id = ? AND status = 'running' AND locked_by = ? AND attempts = ?`, j.ID, j.LockedBy, j.Attempts)
		if err := leaseHeld(res, err, j); err != nil {
			return err
		}
		id, err := rdb.One[int64](ctx, tx, `
			INSERT INTO transcripts (chunk_id, engine_id, engine_version, model, language, text, confidence)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (chunk_id, engine_id, engine_version, model) DO UPDATE
			SET language = EXCLUDED.language, text = EXCLUDED.text,
			    confidence = EXCLUDED.confidence, created_at = now()
			RETURNING id`,
			j.ChunkID, j.EngineID, r.EngineVersion, j.Model, r.Language, r.Text, r.Confidence)
		if err != nil {
			return fmt.Errorf("store: save transcript: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM transcript_segments WHERE transcript_id = ?`, id); err != nil {
			return fmt.Errorf("store: replace segments: %w", err)
		}
		if len(r.Segments) == 0 {
			return nil
		}
		n := len(r.Segments)
		idx, starts, ends := make([]int64, n), make([]int64, n), make([]int64, n)
		texts, speakers, confs := make([]string, n), make([]string, n), make([]float64, n)
		for i, seg := range r.Segments {
			idx[i], starts[i], ends[i] = int64(i), seg.StartMs, seg.EndMs
			texts[i], speakers[i], confs[i] = seg.Text, seg.Speaker, seg.Confidence
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO transcript_segments (transcript_id, idx, start_ms, end_ms, text, confidence, speaker)
			SELECT ?, s.idx, s.start_ms, s.end_ms, s.text, s.confidence, s.speaker
			FROM unnest(CAST(? AS integer[]), CAST(? AS bigint[]), CAST(? AS bigint[]),
			            CAST(? AS text[]), CAST(? AS double precision[]), CAST(? AS text[]))
			     AS s(idx, start_ms, end_ms, text, confidence, speaker)`,
			id, idx, starts, ends, texts, confs, speakers); err != nil {
			return fmt.Errorf("store: save segments: %w", err)
		}
		return nil
	})
}

// RetryJob releases j's lease and schedules its next attempt after delay,
// recording reason. It fails with ErrLeaseLost when j is no longer running
// under its lease.
func (s *Store) RetryJob(ctx context.Context, j Job, delay time.Duration, reason string) error {
	return s.release(ctx, j, StatusPending, delay, reason)
}

// FailJob releases j's lease and marks it failed for good, recording
// reason. It fails with ErrLeaseLost when j is no longer running under its
// lease.
func (s *Store) FailJob(ctx context.Context, j Job, reason string) error {
	return s.release(ctx, j, StatusFailed, 0, reason)
}

// release ends j's lease with status.
func (s *Store) release(ctx context.Context, j Job, status Status, delay time.Duration, reason string) error {
	res, err := s.db.Exec(ctx, `
		UPDATE transcription_jobs
		SET status = ?, next_attempt_at = now() + make_interval(secs => ?), last_error = ?,
		    locked_by = NULL, locked_until = NULL, updated_at = now()
		WHERE id = ? AND status = 'running' AND locked_by = ? AND attempts = ?`,
		string(status), delay.Seconds(), truncate(reason), j.ID, j.LockedBy, j.Attempts)
	return leaseHeld(res, err, j)
}

// leaseHeld reports an update error, or ErrLeaseLost when the update that
// required j's lease changed no row.
func leaseHeld(res interface{ RowsAffected() (int64, error) }, err error, j Job) error {
	if err != nil {
		return fmt.Errorf("store: update job %d: %w", j.ID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update job %d: %w", j.ID, err)
	}
	if n == 0 {
		return fmt.Errorf("%w: job %d", ErrLeaseLost, j.ID)
	}
	return nil
}

// truncate shortens reason to maxReasonBytes of valid UTF-8.
func truncate(reason string) string {
	if len(reason) <= maxReasonBytes {
		return reason
	}
	cut := maxReasonBytes
	for cut > 0 && !utf8.RuneStart(reason[cut]) {
		cut--
	}
	return strings.ToValidUTF8(reason[:cut], "")
}

// EnqueueJobs schedules a job for engineID and model on every chunk f
// selects, and returns how many it scheduled. A chunk that already has a
// done or failed job for the engine and model gets it reset to pending, so
// existing transcripts are redone; pending and running jobs are left
// alone. It fails with ErrUnknownEngine when no engine has engineID.
func (s *Store) EnqueueJobs(ctx context.Context, engineID, model string, f Filter) (int64, error) {
	n, err := rdb.One[int64](ctx, s.db, `SELECT count(*) FROM transcription_engines WHERE id = ?`, engineID)
	if err != nil {
		return 0, fmt.Errorf("store: find engine %q: %w", engineID, err)
	}
	if n == 0 {
		return 0, fmt.Errorf("%w: %q", ErrUnknownEngine, engineID)
	}
	before := f.StartedBeforeMs
	if before <= 0 {
		before = math.MaxInt64
	}
	res, err := s.db.Exec(ctx, `
		INSERT INTO transcription_jobs (chunk_id, engine_id, model)
		SELECT c.id, ?, ? FROM chunks AS c
		WHERE (CAST(? AS text) = '' OR c.device_id = ?)
		  AND (CAST(? AS text) = '' OR c.session_id = ?)
		  AND c.started_at_ms >= ? AND c.started_at_ms < ?
		ON CONFLICT (chunk_id, engine_id, model) DO UPDATE
		SET status = 'pending', attempts = 0, next_attempt_at = now(), last_error = '',
		    locked_by = NULL, locked_until = NULL, updated_at = now()
		WHERE transcription_jobs.status IN ('done', 'failed')`,
		engineID, model, f.DeviceID, f.DeviceID, f.SessionID, f.SessionID, f.StartedFromMs, before)
	if err != nil {
		return 0, fmt.Errorf("store: enqueue jobs: %w", err)
	}
	if n, err = res.RowsAffected(); err != nil {
		return 0, fmt.Errorf("store: enqueue jobs: %w", err)
	}
	return n, nil
}

// PreferredTranscript returns the transcript chunkID shows, with its
// segments: the one from the lowest-priority engine, then the newest. It
// fails with ErrNotFound when the chunk has no transcript.
func (s *Store) PreferredTranscript(ctx context.Context, chunkID string) (Transcript, error) {
	t, err := rdb.One[Transcript](ctx, s.db, `
		SELECT id, chunk_id, engine_id, engine_version, model, language, text, confidence, priority, created_at
		FROM preferred_transcripts WHERE chunk_id = ?`, chunkID)
	if errors.Is(err, rdb.ErrNotFound) {
		return Transcript{}, fmt.Errorf("%w: transcript for chunk %q", ErrNotFound, chunkID)
	}
	if err != nil {
		return Transcript{}, fmt.Errorf("store: read transcript: %w", err)
	}
	t.Segments, err = rdb.All[Segment](ctx, s.db, `
		SELECT start_ms, end_ms, text, confidence, speaker
		FROM transcript_segments WHERE transcript_id = ? ORDER BY idx`, t.ID)
	if err != nil {
		return Transcript{}, fmt.Errorf("store: read segments: %w", err)
	}
	return t, nil
}
