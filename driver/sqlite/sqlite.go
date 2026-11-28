package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"strings"

	"github.com/brian-nunez/bkit/rdb"
	rdbsqlite "github.com/brian-nunez/bkit/rdb/drivers/sqlite"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/domain"
)

// migrations holds the schema, applied in version order by Open. rdb reads
// migrations from the root of the file system, so they sit beside this file.
//
//go:embed *.sql
var migrations embed.FS

// Index is a SQLite-backed port.Index.
type Index struct {
	db *rdb.DB
}

// Open opens or creates the database at path, applies pending migrations,
// and returns the Index. Use ":memory:" for a private in-memory database.
func Open(ctx context.Context, path string) (*Index, error) {
	db, err := rdbsqlite.Open(ctx, rdbsqlite.Config{Path: path})
	if err != nil {
		return nil, err
	}
	if _, err := db.Migrate(ctx, migrations); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &Index{db: db}, nil
}

// Close releases the database.
func (x *Index) Close() error {
	return x.db.Close()
}

// CreateSession implements port.Index.
func (x *Index) CreateSession(ctx context.Context, s domain.Session) error {
	_, err := x.db.Exec(ctx,
		`INSERT INTO sessions (id, device_id, started_at_ms, sample_rate, channels, codec) VALUES (?, ?, ?, ?, ?, ?)`,
		string(s.ID), s.DeviceID, s.StartedAtMs, s.Format.SampleRate, s.Format.Channels, string(s.Codec))
	return err
}

// EndSession implements port.Index.
func (x *Index) EndSession(ctx context.Context, id chunkid.SessionID, endedAtMs int64) error {
	res, err := x.db.Exec(ctx, `UPDATE sessions SET ended_at_ms = ? WHERE id = ?`, endedAtMs, string(id))
	return affected(res, err)
}

// AddChunk implements port.Index.
func (x *Index) AddChunk(ctx context.Context, c domain.Chunk, transcribe []domain.EngineID) error {
	return x.db.Tx(ctx, func(tx *rdb.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO chunks (id, session_id, seq, started_at_ms, duration_ms, byte_size, sha256, codec, sharing, state)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.ID.String(), string(c.ID.Session), c.ID.Seq, c.StartedAtMs, c.DurationMs, c.Size,
			c.SHA256[:], string(c.Codec), c.Sharing, string(c.State)); err != nil {
			return err
		}
		if c.Sharing {
			if _, err := tx.Exec(ctx, `INSERT INTO upload_jobs (chunk_id, next_attempt_ms) VALUES (?, 0)`, c.ID.String()); err != nil {
				return err
			}
		}
		for _, e := range transcribe {
			if _, err := tx.Exec(ctx,
				`INSERT INTO transcripts (chunk_id, engine_id, status, created_at_ms) VALUES (?, ?, 'pending', ?)`,
				c.ID.String(), string(e), c.EndedAtMs()); err != nil {
				return err
			}
		}
		return nil
	})
}

// chunkColumns selects a chunk row from the alias c.
const chunkColumns = `c.id, c.started_at_ms, c.duration_ms, c.byte_size, c.sha256, c.codec, c.sharing, c.state,
	COALESCE(c.acked_at_ms, 0) AS acked_at_ms`

// chunkRow is the scanned form of chunkColumns.
type chunkRow struct {
	ID          string `db:"id"`
	StartedAtMs int64  `db:"started_at_ms"`
	DurationMs  int64  `db:"duration_ms"`
	Size        int64  `db:"byte_size"`
	SHA256      []byte `db:"sha256"`
	Codec       string `db:"codec"`
	Sharing     bool   `db:"sharing"`
	State       string `db:"state"`
	AckedAtMs   int64  `db:"acked_at_ms"`
}

// chunk converts a scanned row to a domain.Chunk.
func (r chunkRow) chunk() (domain.Chunk, error) {
	id, err := chunkid.Parse(r.ID)
	if err != nil {
		return domain.Chunk{}, err
	}
	c := domain.Chunk{
		ID:          id,
		StartedAtMs: r.StartedAtMs,
		DurationMs:  r.DurationMs,
		Size:        r.Size,
		Codec:       ingest.Codec(r.Codec),
		Sharing:     r.Sharing,
		State:       domain.ChunkState(r.State),
		AckedAtMs:   r.AckedAtMs,
	}
	if copy(c.SHA256[:], r.SHA256) != len(c.SHA256) {
		return domain.Chunk{}, fmt.Errorf("sqlite: chunk %s has a %d-byte sha256", r.ID, len(r.SHA256))
	}
	return c, nil
}

// jobRow is a chunk row with a job's engine and attempt count.
type jobRow struct {
	chunkRow
	Engine   string `db:"engine_id"`
	Attempts int    `db:"attempts"`
}

// DueUploads implements port.Index.
func (x *Index) DueUploads(ctx context.Context, nowMs int64, limit int) ([]domain.UploadJob, error) {
	rows, err := rdb.All[jobRow](ctx, x.db,
		`SELECT `+chunkColumns+`, '' AS engine_id, u.attempts
		 FROM upload_jobs u JOIN chunks c ON c.id = u.chunk_id
		 WHERE u.next_attempt_ms <= ?
		 ORDER BY c.started_at_ms, c.id LIMIT ?`, nowMs, limit)
	if err != nil {
		return nil, err
	}
	out := make([]domain.UploadJob, 0, len(rows))
	for _, r := range rows {
		c, err := r.chunk()
		if err != nil {
			return nil, err
		}
		out = append(out, domain.UploadJob{Chunk: c, Attempts: r.Attempts})
	}
	return out, nil
}

// MarkUploaded implements port.Index.
func (x *Index) MarkUploaded(ctx context.Context, id chunkid.ID, ackedAtMs int64) error {
	return x.db.Tx(ctx, func(tx *rdb.Tx) error {
		res, err := tx.Exec(ctx, `UPDATE chunks SET state = 'acked', acked_at_ms = ? WHERE id = ?`, ackedAtMs, id.String())
		if err := affected(res, err); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM upload_jobs WHERE chunk_id = ?`, id.String())
		return err
	})
}

// DeferUpload implements port.Index.
func (x *Index) DeferUpload(ctx context.Context, id chunkid.ID, nextAttemptMs int64, reason string) error {
	res, err := x.db.Exec(ctx,
		`UPDATE upload_jobs SET attempts = attempts + 1, next_attempt_ms = ?, last_error = ? WHERE chunk_id = ?`,
		nextAttemptMs, reason, id.String())
	return affected(res, err)
}

// RetentionCandidates implements port.Index. It returns only chunks the
// retention rule could delete: captured with sharing off, or acked.
func (x *Index) RetentionCandidates(ctx context.Context, cutoffMs int64, limit int) ([]domain.Chunk, error) {
	rows, err := rdb.All[chunkRow](ctx, x.db,
		`SELECT `+chunkColumns+` FROM chunks c
		 WHERE c.started_at_ms + c.duration_ms <= ? AND (c.sharing = 0 OR c.state = 'acked')
		 ORDER BY c.started_at_ms, c.id LIMIT ?`, cutoffMs, limit)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Chunk, 0, len(rows))
	for _, r := range rows {
		c, err := r.chunk()
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// DeleteChunk implements port.Index.
func (x *Index) DeleteChunk(ctx context.Context, id chunkid.ID) error {
	res, err := x.db.Exec(ctx, `DELETE FROM chunks WHERE id = ?`, id.String())
	return affected(res, err)
}

// RegisterEngine implements port.Index.
func (x *Index) RegisterEngine(ctx context.Context, e domain.Engine) error {
	_, err := x.db.Exec(ctx,
		`INSERT INTO transcription_engines (id, version, location, priority) VALUES (?, ?, ?, ?)
		 ON CONFLICT (id) DO UPDATE SET version = excluded.version, location = excluded.location,
		   priority = excluded.priority, enabled = 1`,
		string(e.ID), e.Version, string(e.Location), e.Priority)
	return err
}

// PendingTranscripts implements port.Index.
func (x *Index) PendingTranscripts(ctx context.Context, nowMs int64, limit int) ([]domain.TranscriptJob, error) {
	rows, err := rdb.All[jobRow](ctx, x.db,
		`SELECT `+chunkColumns+`, t.engine_id, t.attempts
		 FROM transcripts t JOIN chunks c ON c.id = t.chunk_id
		 WHERE t.status = 'pending' AND t.next_attempt_ms <= ?
		 ORDER BY c.started_at_ms, c.id, t.engine_id LIMIT ?`, nowMs, limit)
	if err != nil {
		return nil, err
	}
	out := make([]domain.TranscriptJob, 0, len(rows))
	for _, r := range rows {
		c, err := r.chunk()
		if err != nil {
			return nil, err
		}
		out = append(out, domain.TranscriptJob{Chunk: c, Engine: domain.EngineID(r.Engine), Attempts: r.Attempts})
	}
	return out, nil
}

// SaveTranscript implements port.Index.
func (x *Index) SaveTranscript(ctx context.Context, t domain.Transcript, completedAtMs int64) error {
	return x.db.Tx(ctx, func(tx *rdb.Tx) error {
		id, err := rdb.One[int64](ctx, tx,
			`UPDATE transcripts
			 SET status = 'done', engine_version = ?, model = ?, language = ?, text = ?, error = '', completed_at_ms = ?
			 WHERE chunk_id = ? AND engine_id = ? AND status = 'pending'
			 RETURNING id`,
			t.EngineVersion, t.Model, t.Language, t.Text, completedAtMs, t.ChunkID.String(), string(t.Engine))
		if err != nil {
			return err
		}
		for i, s := range t.Segments {
			if _, err := tx.Exec(ctx,
				`INSERT INTO transcript_segments (transcript_id, idx, start_ms, end_ms, text, confidence) VALUES (?, ?, ?, ?, ?, ?)`,
				id, i, s.StartMs, s.EndMs, s.Text, s.Confidence); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeferTranscript implements port.Index.
func (x *Index) DeferTranscript(ctx context.Context, id chunkid.ID, engine domain.EngineID, nextAttemptMs int64, reason string) error {
	res, err := x.db.Exec(ctx,
		`UPDATE transcripts SET attempts = attempts + 1, next_attempt_ms = ?, error = ?
		 WHERE chunk_id = ? AND engine_id = ? AND status = 'pending'`,
		nextAttemptMs, reason, id.String(), string(engine))
	return affected(res, err)
}

// hitRow is one scanned search result.
type hitRow struct {
	ChunkID     string `db:"chunk_id"`
	StartedAtMs int64  `db:"started_at_ms"`
	StartMs     int64  `db:"start_ms"`
	EndMs       int64  `db:"end_ms"`
	Text        string `db:"text"`
}

// Search implements port.Index. The query matches as a phrase, so FTS5
// operators in user input are treated as text.
func (x *Index) Search(ctx context.Context, query string, limit int) ([]domain.Hit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	phrase := `"` + strings.ReplaceAll(query, `"`, `""`) + `"`
	rows, err := rdb.All[hitRow](ctx, x.db,
		`SELECT c.id AS chunk_id, c.started_at_ms, s.start_ms, s.end_ms, s.text
		 FROM transcript_segments_fts f
		 JOIN transcript_segments s ON s.id = f.rowid
		 JOIN preferred_transcripts p ON p.id = s.transcript_id
		 JOIN chunks c ON c.id = p.chunk_id
		 WHERE transcript_segments_fts MATCH ?
		 ORDER BY f.rank, c.started_at_ms, s.idx LIMIT ?`, phrase, limit)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Hit, 0, len(rows))
	for _, r := range rows {
		id, err := chunkid.Parse(r.ChunkID)
		if err != nil {
			return nil, err
		}
		out = append(out, domain.Hit{ChunkID: id, StartedAtMs: r.StartedAtMs, StartMs: r.StartMs, EndMs: r.EndMs, Text: r.Text})
	}
	return out, nil
}

// affected turns an update that touched no rows into domain.ErrNotFound.
func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return domain.ErrNotFound
	}
	return nil
}
