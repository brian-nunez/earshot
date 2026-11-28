//go:build integration

package store_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/brian-nunez/bkit/objex/drivers/memory"
	"github.com/brian-nunez/bkit/rdb"
	"github.com/brian-nunez/bkit/rdb/drivers/postgres"

	"github.com/brian-nunez/earshot/api/chunkid"
	wire "github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/server/ingest"
	"github.com/brian-nunez/earshot/server/store"
	"github.com/brian-nunez/earshot/server/transcribe"
)

// newDB creates a fresh database on the server EARSHOT_TEST_DATABASE_URL
// names, migrates it, and drops it when the test ends.
func newDB(t *testing.T) (*store.Store, *rdb.DB) {
	t.Helper()
	raw := os.Getenv("EARSHOT_TEST_DATABASE_URL")
	if raw == "" {
		t.Fatal("EARSHOT_TEST_DATABASE_URL is not set; point it at a Postgres server, such as postgres://postgres:pw@localhost:55432/postgres?sslmode=disable")
	}
	ctx := context.Background()
	admin, err := rdb.Open(ctx, raw, postgres.Driver())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal(err)
	}
	name := "earshot_test_" + hex.EncodeToString(suffix[:])
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	db, err := rdb.Open(ctx, u.String(), postgres.Driver())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	s := store.New(db)
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return s, db
}

func exec(t *testing.T, db *rdb.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func count(t *testing.T, db *rdb.DB, query string, args ...any) int64 {
	t.Helper()
	n, err := rdb.One[int64](t.Context(), db, query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func testChunk(id, device string, startedAtMs int64, content string) store.Chunk {
	sum := sha256.Sum256([]byte(content))
	return store.Chunk{
		ID: id, SessionID: "S" + id, Seq: 0, DeviceID: device, StartedAtMs: startedAtMs,
		DurationMs: 30_000, Codec: "opus", ByteSize: int64(len(content)), SHA256: sum[:],
		Bucket: "audio", ObjectKey: "chunks/" + device + "/" + id + ".opus",
	}
}

func record(t *testing.T, s *store.Store, c store.Chunk) {
	t.Helper()
	if created, err := s.RecordChunk(t.Context(), c); err != nil || !created {
		t.Fatalf("record %s: created %v, err %v", c.ID, created, err)
	}
}

func TestMigrateTwice(t *testing.T) {
	s, _ := newDB(t)
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestRecordChunk(t *testing.T) {
	s, db := newDB(t)
	ctx := t.Context()
	if err := s.SyncServerEngines(ctx, []store.Engine{{ID: "server.a", Priority: 300}, {ID: "server.b", Priority: 310}}); err != nil {
		t.Fatal(err)
	}
	exec(t, db, `UPDATE transcription_engines SET config = '{"model": "large"}' WHERE id = 'server.b'`)
	exec(t, db, `INSERT INTO transcription_engines (id, location, priority) VALUES ('device.whisper', 'device', 100)`)
	if err := s.SyncServerEngines(ctx, []store.Engine{{ID: "server.a", Priority: 301}, {ID: "server.b", Priority: 310}}); err != nil {
		t.Fatal(err)
	}

	c := testChunk("c1", "dev", 1000, "audio")
	record(t, s, c)
	got, err := s.Chunk(ctx, "c1")
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != c.SessionID || got.DeviceID != "dev" || !bytes.Equal(got.SHA256, c.SHA256) ||
		got.ObjectKey != c.ObjectKey || got.ReceivedAt.IsZero() {
		t.Fatalf("chunk = %+v", got)
	}
	if n := count(t, db, `SELECT count(*) FROM transcription_jobs WHERE chunk_id = 'c1'`); n != 2 {
		t.Fatalf("jobs = %d, want one per enabled server engine", n)
	}
	if n := count(t, db, `SELECT count(*) FROM transcription_jobs WHERE engine_id = 'server.b' AND model = 'large'`); n != 1 {
		t.Fatal("job model does not come from engine config")
	}
	if n := count(t, db, `SELECT count(*) FROM transcription_engines WHERE id = 'server.b' AND config->>'model' = 'large'`); n != 1 {
		t.Fatal("sync overwrote engine config")
	}

	// Same chunk again: no new row, no new jobs.
	if created, err := s.RecordChunk(ctx, c); err != nil || created {
		t.Fatalf("duplicate: created %v, err %v", created, err)
	}
	// Same ID, different content.
	if _, err := s.RecordChunk(ctx, testChunk("c1", "dev", 1000, "other")); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("conflict: %v", err)
	}
	// Different ID in the same position.
	clash := testChunk("c2", "dev", 1000, "audio")
	clash.SessionID = c.SessionID
	if _, err := s.RecordChunk(ctx, clash); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("position clash: %v", err)
	}
	if n := count(t, db, `SELECT count(*) FROM chunks`); n != 1 {
		t.Fatalf("chunks = %d", n)
	}
	if n := count(t, db, `SELECT count(*) FROM transcription_jobs`); n != 2 {
		t.Fatalf("jobs = %d", n)
	}

	// Disabling an engine stops new jobs for it.
	if err := s.SyncServerEngines(ctx, []store.Engine{{ID: "server.a", Priority: 300}}); err != nil {
		t.Fatal(err)
	}
	record(t, s, testChunk("c3", "dev", 2000, "x"))
	if n := count(t, db, `SELECT count(*) FROM transcription_jobs WHERE chunk_id = 'c3'`); n != 1 {
		t.Fatalf("jobs after disable = %d", n)
	}
	if n := count(t, db, `SELECT count(*) FROM transcription_engines WHERE enabled`); n != 2 {
		t.Fatalf("enabled engines = %d, want server.a and the device engine", n)
	}

	if _, err := s.Chunk(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing chunk: %v", err)
	}
}

func setupJobs(t *testing.T, n int) (*store.Store, *rdb.DB) {
	t.Helper()
	s, db := newDB(t)
	if err := s.SyncServerEngines(t.Context(), []store.Engine{{ID: "server.a", Priority: 300}}); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		record(t, s, testChunk("c"+string(rune('a'+i%26))+string(rune('a'+i/26)), "dev", int64(i), "audio"))
	}
	return s, db
}

func TestClaimJobsSkipsLocked(t *testing.T) {
	const jobs = 40
	s, _ := setupJobs(t, jobs)
	var mu sync.Mutex
	seen := map[int64]int{}
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for {
				claimed, err := s.ClaimJobs(context.Background(), "w"+string(rune('0'+w)), []string{"server.a"}, time.Minute, 3)
				if err != nil {
					t.Error(err)
					return
				}
				if len(claimed) == 0 {
					return
				}
				mu.Lock()
				for _, j := range claimed {
					seen[j.ID]++
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(seen) != jobs {
		t.Fatalf("claimed %d distinct jobs, want %d", len(seen), jobs)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("job %d claimed %d times", id, n)
		}
	}
}

func TestClaimJobsLeases(t *testing.T) {
	s, db := setupJobs(t, 1)
	ctx := t.Context()
	if got, err := s.ClaimJobs(ctx, "w1", nil, time.Minute, 5); err != nil || len(got) != 0 {
		t.Fatalf("no engines: %v %v", got, err)
	}
	if got, err := s.ClaimJobs(ctx, "w1", []string{"server.other"}, time.Minute, 5); err != nil || len(got) != 0 {
		t.Fatalf("other engine: %v %v", got, err)
	}
	jobs, err := s.ClaimJobs(ctx, "w1", []string{"server.a"}, time.Minute, 5)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("claim: %v %v", jobs, err)
	}
	j := jobs[0]
	if j.Attempts != 1 || j.LockedBy != "w1" || j.Codec != "opus" || j.Bucket != "audio" || j.ObjectKey == "" || j.EngineID != "server.a" {
		t.Fatalf("job = %+v", j)
	}
	if got, _ := s.ClaimJobs(ctx, "w2", []string{"server.a"}, time.Minute, 5); len(got) != 0 {
		t.Fatal("claimed a job under a live lease")
	}
	exec(t, db, `UPDATE transcription_jobs SET locked_until = now() - interval '1 second'`)
	again, err := s.ClaimJobs(ctx, "w2", []string{"server.a"}, time.Minute, 5)
	if err != nil || len(again) != 1 || again[0].Attempts != 2 || again[0].LockedBy != "w2" {
		t.Fatalf("reclaim: %+v %v", again, err)
	}
	// The first worker lost its lease.
	if err := s.CompleteJob(ctx, j, store.Result{EngineVersion: "1"}); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("complete after loss: %v", err)
	}
	if err := s.RetryJob(ctx, j, time.Second, "x"); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("retry after loss: %v", err)
	}
	if err := s.FailJob(ctx, j, "x"); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("fail after loss: %v", err)
	}
}

func TestRetryAndFail(t *testing.T) {
	s, db := setupJobs(t, 1)
	ctx := t.Context()
	claim := func() store.Job {
		t.Helper()
		jobs, err := s.ClaimJobs(ctx, "w", []string{"server.a"}, time.Minute, 1)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("claim: %v %v", jobs, err)
		}
		return jobs[0]
	}
	j := claim()
	if err := s.RetryJob(ctx, j, time.Hour, "engine timed out"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM transcription_jobs WHERE status = 'pending' AND locked_by IS NULL
		AND next_attempt_at > now() + interval '59 minutes' AND last_error = 'engine timed out'`); n != 1 {
		t.Fatal("retry did not schedule the next attempt")
	}
	if got, _ := s.ClaimJobs(ctx, "w", []string{"server.a"}, time.Minute, 1); len(got) != 0 {
		t.Fatal("claimed a job before its next attempt")
	}
	exec(t, db, `UPDATE transcription_jobs SET next_attempt_at = now()`)
	j = claim()
	if j.Attempts != 2 {
		t.Fatalf("attempts = %d", j.Attempts)
	}
	if err := s.FailJob(ctx, j, "bad audio"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM transcription_jobs WHERE status = 'failed' AND last_error = 'bad audio'`); n != 1 {
		t.Fatal("job not failed")
	}
}

func TestCompleteAndPrefer(t *testing.T) {
	s, db := setupJobs(t, 1)
	ctx := t.Context()
	jobs, err := s.ClaimJobs(ctx, "w", []string{"server.a"}, time.Minute, 1)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	j := jobs[0]
	if _, err := s.PreferredTranscript(ctx, j.ChunkID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("before transcript: %v", err)
	}
	r := store.Result{EngineVersion: "1.0", Language: "en", Text: "hello world", Confidence: 0.75, Segments: []store.Segment{
		{StartMs: 0, EndMs: 400, Text: "hello", Confidence: 0.5, Speaker: "a"},
		{StartMs: 400, EndMs: 800, Text: "world", Confidence: 1},
	}}
	if err := s.CompleteJob(ctx, j, r); err != nil {
		t.Fatal(err)
	}
	got, err := s.PreferredTranscript(ctx, j.ChunkID)
	if err != nil {
		t.Fatal(err)
	}
	if got.EngineID != "server.a" || got.Text != "hello world" || got.Priority != 300 || len(got.Segments) != 2 ||
		got.Segments[0] != r.Segments[0] || got.Segments[1] != r.Segments[1] {
		t.Fatalf("transcript = %+v", got)
	}
	if n := count(t, db, `SELECT count(*) FROM transcription_jobs WHERE status = 'done' AND locked_by IS NULL`); n != 1 {
		t.Fatal("job not done")
	}
	if n := count(t, db, `SELECT count(*) FROM transcript_segments WHERE to_tsvector('simple', text) @@ to_tsquery('simple', 'world')`); n != 1 {
		t.Fatal("segment search failed")
	}

	// Re-running the same engine version replaces the transcript.
	if n, err := s.EnqueueJobs(ctx, "server.a", "", store.Filter{}); err != nil || n != 1 {
		t.Fatalf("enqueue: %d %v", n, err)
	}
	jobs, err = s.ClaimJobs(ctx, "w", []string{"server.a"}, time.Minute, 1)
	if err != nil || len(jobs) != 1 || jobs[0].Attempts != 1 {
		t.Fatal(jobs, err)
	}
	if err := s.CompleteJob(ctx, jobs[0], store.Result{EngineVersion: "1.0", Text: "redone"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.PreferredTranscript(ctx, j.ChunkID); got.Text != "redone" || len(got.Segments) != 0 {
		t.Fatalf("replaced transcript = %+v", got)
	}
	if n := count(t, db, `SELECT count(*) FROM transcripts`); n != 1 {
		t.Fatalf("transcripts = %d", n)
	}

	// A newer engine version adds a transcript; the newest wins a tie.
	exec(t, db, `INSERT INTO transcripts (chunk_id, engine_id, engine_version, text, created_at)
		VALUES (?, 'server.a', '2.0', 'newer', now() + interval '1 minute')`, j.ChunkID)
	if got, _ := s.PreferredTranscript(ctx, j.ChunkID); got.Text != "newer" {
		t.Fatalf("newest = %q", got.Text)
	}
	// A device engine outranks the server whatever its age.
	exec(t, db, `INSERT INTO transcription_engines (id, location, priority) VALUES ('device.whisper', 'device', 100)`)
	exec(t, db, `INSERT INTO transcripts (chunk_id, engine_id, engine_version, text, created_at)
		VALUES (?, 'device.whisper', '1', 'from device', now() - interval '1 day')`, j.ChunkID)
	if got, _ := s.PreferredTranscript(ctx, j.ChunkID); got.Text != "from device" || got.Priority != 100 {
		t.Fatalf("preferred = %+v", got)
	}
	// A disabled engine never supplies the preferred transcript.
	exec(t, db, `UPDATE transcription_engines SET enabled = false WHERE id = 'device.whisper'`)
	if got, _ := s.PreferredTranscript(ctx, j.ChunkID); got.Text != "newer" {
		t.Fatalf("preferred with device engine disabled = %+v", got)
	}
	// Deleting a chunk cascades to transcripts, segments, and jobs.
	exec(t, db, `DELETE FROM chunks`)
	if n := count(t, db, `SELECT (SELECT count(*) FROM transcripts) + (SELECT count(*) FROM transcription_jobs)`); n != 0 {
		t.Fatalf("rows left after delete: %d", n)
	}
}

func TestEnqueueJobs(t *testing.T) {
	s, db := newDB(t)
	ctx := t.Context()
	if err := s.SyncServerEngines(ctx, []store.Engine{{ID: "server.a", Priority: 300}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnqueueJobs(ctx, "server.none", "", store.Filter{}); !errors.Is(err, store.ErrUnknownEngine) {
		t.Fatalf("unknown engine: %v", err)
	}
	record(t, s, testChunk("a1", "alpha", 100, "1"))
	record(t, s, testChunk("a2", "alpha", 200, "2"))
	record(t, s, testChunk("b1", "beta", 300, "3"))
	exec(t, db, `DELETE FROM transcription_jobs`)

	cases := []struct {
		f    store.Filter
		want int64
	}{
		{store.Filter{DeviceID: "alpha"}, 2},
		{store.Filter{SessionID: "Sb1"}, 1},
		{store.Filter{StartedFromMs: 150, StartedBeforeMs: 300}, 1},
		{store.Filter{StartedFromMs: 150}, 2},
		{store.Filter{DeviceID: "gamma"}, 0},
	}
	for i, c := range cases {
		n, err := s.EnqueueJobs(ctx, "server.a", "model"+string(rune('0'+i)), c.f)
		if err != nil || n != c.want {
			t.Errorf("filter %+v: n %d, err %v, want %d", c.f, n, err, c.want)
		}
	}

	// Pending and running jobs are left alone; done and failed ones reset.
	exec(t, db, `DELETE FROM transcription_jobs`)
	if n, _ := s.EnqueueJobs(ctx, "server.a", "", store.Filter{}); n != 3 {
		t.Fatalf("initial enqueue = %d", n)
	}
	if n, _ := s.EnqueueJobs(ctx, "server.a", "", store.Filter{}); n != 0 {
		t.Fatalf("enqueue over pending = %d", n)
	}
	exec(t, db, `UPDATE transcription_jobs SET status = 'done', attempts = 2 WHERE chunk_id = 'a1'`)
	exec(t, db, `UPDATE transcription_jobs SET status = 'failed', attempts = 5 WHERE chunk_id = 'a2'`)
	exec(t, db, `UPDATE transcription_jobs SET status = 'running', locked_by = 'w' WHERE chunk_id = 'b1'`)
	if n, _ := s.EnqueueJobs(ctx, "server.a", "", store.Filter{}); n != 2 {
		t.Fatalf("enqueue over done and failed = %d", n)
	}
	if n := count(t, db, `SELECT count(*) FROM transcription_jobs WHERE status = 'pending' AND attempts = 0`); n != 2 {
		t.Fatalf("reset jobs = %d", n)
	}
}

// TestEndToEnd uploads through the HTTP handler into Postgres and a memory
// bucket, proves a re-upload adds nothing, and transcribes the chunk.
func TestEndToEnd(t *testing.T) {
	s, db := newDB(t)
	ctx := t.Context()
	client := memory.New()
	if err := client.CreateBucket(ctx, "audio"); err != nil {
		t.Fatal(err)
	}
	bucket := client.Bucket("audio")
	worker, err := transcribe.NewWorker(transcribe.Config{Store: s, Bucket: bucket, ID: "w1"})
	if err != nil {
		t.Fatal(err)
	}
	engine := &echoEngine{}
	if err := worker.Register(engine); err != nil {
		t.Fatal(err)
	}
	if err := worker.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	auth, err := ingest.NewStaticTokens("tok")
	if err != nil {
		t.Fatal(err)
	}
	h, err := ingest.New(ingest.Config{Store: s, Bucket: bucket, BucketName: "audio", Auth: auth})
	if err != nil {
		t.Fatal(err)
	}

	session, err := chunkid.NewSessionID(1_700_000_000_000, [10]byte{9})
	if err != nil {
		t.Fatal(err)
	}
	id, err := chunkid.New(session, 0)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("spoken words")
	c := wire.Chunk{ID: id, DeviceID: "phone-1", StartedAtMs: 1_700_000_000_000, DurationMs: 30_000, SHA256: sha256.Sum256(body), Codec: wire.CodecWAV}
	for i := range 3 {
		r := httptest.NewRequest(http.MethodPut, c.Path(), bytes.NewReader(body))
		c.WriteHeaders(r.Header)
		r.Header.Set("Authorization", "Bearer tok")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("upload %d: %d %s", i, w.Code, w.Body)
		}
	}
	if n := count(t, db, `SELECT count(*) FROM chunks`); n != 1 {
		t.Fatalf("chunk rows = %d", n)
	}
	objects := 0
	for _, err := range bucket.List(ctx) {
		if err != nil {
			t.Fatal(err)
		}
		objects++
	}
	if objects != 1 {
		t.Fatalf("objects = %d", objects)
	}

	if ran, err := worker.RunOnce(ctx); err != nil || !ran {
		t.Fatalf("worker: ran %v, err %v", ran, err)
	}
	got, err := s.PreferredTranscript(ctx, id.String())
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "spoken words" || got.EngineVersion != "1" {
		t.Fatalf("transcript = %+v", got)
	}

	// Retranscription with a new model runs asynchronously.
	if n, err := worker.Retranscribe(ctx, "server.echo", "v2", store.Filter{DeviceID: "phone-1"}); err != nil || n != 1 {
		t.Fatalf("retranscribe: %d %v", n, err)
	}
	if ran, err := worker.RunOnce(ctx); err != nil || !ran {
		t.Fatalf("worker: ran %v, err %v", ran, err)
	}
	if n := count(t, db, `SELECT count(*) FROM transcripts WHERE chunk_id = ?`, id.String()); n != 2 {
		t.Fatalf("transcripts = %d, want one per model", n)
	}
}

// echoEngine transcribes audio as its own bytes.
type echoEngine struct{}

func (*echoEngine) ID() string      { return "server.echo" }
func (*echoEngine) Version() string { return "1" }
func (*echoEngine) Priority() int   { return transcribe.PriorityServer }

func (*echoEngine) Transcribe(_ context.Context, req transcribe.Request) (transcribe.Transcript, error) {
	return transcribe.Transcript{Text: string(req.Audio), Segments: []transcribe.Segment{{EndMs: 1000, Text: string(req.Audio)}}}, nil
}

// TestDatabaseErrors drives each query's failure path: values Postgres
// rejects, and a closed pool.
func TestDatabaseErrors(t *testing.T) {
	s, db := newDB(t)
	ctx := t.Context()
	if err := s.SyncServerEngines(ctx, []store.Engine{{ID: "bad\x00id", Priority: 300}}); err == nil {
		t.Error("engine id with NUL accepted")
	}
	if err := s.SyncServerEngines(ctx, []store.Engine{{ID: "server.a", Priority: 300}}); err != nil {
		t.Fatal(err)
	}
	bad := testChunk("c1", "dev", 0, "a")
	bad.SHA256 = []byte{1}
	if _, err := s.RecordChunk(ctx, bad); err == nil {
		t.Error("short sha256 accepted")
	}
	if _, err := s.RecordChunk(ctx, testChunk("c1", "bad\x00dev", 0, "a")); err == nil {
		t.Error("device id with NUL accepted")
	}
	record(t, s, testChunk("c1", "dev", 0, "a"))
	if _, err := s.EnqueueJobs(ctx, "server.a", "bad\x00model", store.Filter{}); err == nil {
		t.Error("model with NUL accepted")
	}

	claim := func() store.Job {
		t.Helper()
		jobs, err := s.ClaimJobs(ctx, "w", []string{"server.a"}, time.Minute, 1)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("claim: %v %v", jobs, err)
		}
		return jobs[0]
	}
	j := claim()
	if err := s.CompleteJob(ctx, j, store.Result{EngineVersion: "1", Text: "bad\x00text"}); err == nil {
		t.Error("transcript with NUL accepted")
	}
	if err := s.CompleteJob(ctx, j, store.Result{EngineVersion: "1", Segments: []store.Segment{{Text: "bad\x00"}}}); err == nil {
		t.Error("segment with NUL accepted")
	}

	// Renamed tables make later statements in a transaction fail.
	exec(t, db, `ALTER TABLE transcription_jobs RENAME TO transcription_jobs_gone`)
	if _, err := s.RecordChunk(ctx, testChunk("c2", "dev", 0, "b")); err == nil {
		t.Error("enqueue into a missing table succeeded")
	}
	if n := count(t, db, `SELECT count(*) FROM chunks WHERE id = 'c2'`); n != 0 {
		t.Error("failed record left a chunk row")
	}
	exec(t, db, `ALTER TABLE transcription_jobs_gone RENAME TO transcription_jobs`)
	exec(t, db, `ALTER TABLE transcription_engines RENAME TO engines_gone`)
	if err := s.SyncServerEngines(ctx, nil); err == nil {
		t.Error("disable on a missing table succeeded")
	}
	exec(t, db, `ALTER TABLE engines_gone RENAME TO transcription_engines`)
	if err := s.CompleteJob(ctx, j, store.Result{EngineVersion: "1", Text: "ok"}); err != nil {
		t.Fatal(err)
	}
	exec(t, db, `ALTER TABLE transcript_segments RENAME TO segments_gone`)
	if _, err := s.PreferredTranscript(ctx, "c1"); err == nil {
		t.Error("segment read from a missing table succeeded")
	}
	exec(t, db, `ALTER TABLE segments_gone RENAME TO transcript_segments`)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err == nil {
		t.Error("Migrate on closed pool succeeded")
	}
	if err := s.SyncServerEngines(ctx, nil); err == nil {
		t.Error("SyncServerEngines on closed pool succeeded")
	}
	if _, err := s.Chunk(ctx, "c1"); err == nil || errors.Is(err, store.ErrNotFound) {
		t.Errorf("Chunk on closed pool: %v", err)
	}
	if _, err := s.RecordChunk(ctx, testChunk("c3", "dev", 0, "c")); err == nil {
		t.Error("RecordChunk on closed pool succeeded")
	}
	if _, err := s.ClaimJobs(ctx, "w", []string{"server.a"}, time.Minute, 1); err == nil {
		t.Error("ClaimJobs on closed pool succeeded")
	}
	if err := s.CompleteJob(ctx, j, store.Result{}); err == nil {
		t.Error("CompleteJob on closed pool succeeded")
	}
	if err := s.RetryJob(ctx, j, 0, ""); err == nil {
		t.Error("RetryJob on closed pool succeeded")
	}
	if _, err := s.EnqueueJobs(ctx, "server.a", "", store.Filter{}); err == nil {
		t.Error("EnqueueJobs on closed pool succeeded")
	}
	if _, err := s.PreferredTranscript(ctx, "c1"); err == nil || errors.Is(err, store.ErrNotFound) {
		t.Errorf("PreferredTranscript on closed pool: %v", err)
	}
}

// TestStaleAttemptCannotFinish checks the lease fence: a worker holding an
// earlier attempt of a reclaimed job, even under the same worker ID, can
// neither complete nor release it.
func TestStaleAttemptCannotFinish(t *testing.T) {
	s, db := setupJobs(t, 1)
	ctx := t.Context()
	first, err := s.ClaimJobs(ctx, "w", []string{"server.a"}, time.Minute, 1)
	if err != nil || len(first) != 1 {
		t.Fatal(first, err)
	}
	exec(t, db, `UPDATE transcription_jobs SET locked_until = now() - interval '1 second'`)
	second, err := s.ClaimJobs(ctx, "w", []string{"server.a"}, time.Minute, 1)
	if err != nil || len(second) != 1 || second[0].Attempts != first[0].Attempts+1 {
		t.Fatal(second, err)
	}
	if err := s.CompleteJob(ctx, first[0], store.Result{EngineVersion: "1", Text: "stale"}); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("stale CompleteJob = %v", err)
	}
	if err := s.RetryJob(ctx, first[0], time.Second, "stale"); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("stale RetryJob = %v", err)
	}
	if err := s.CompleteJob(ctx, second[0], store.Result{EngineVersion: "1", Text: "fresh"}); err != nil {
		t.Fatal(err)
	}
}
