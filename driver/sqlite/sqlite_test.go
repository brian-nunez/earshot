package sqlite_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brian-nunez/bkit/rdb"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/domain"
	"github.com/brian-nunez/earshot/driver/sqlite"
)

var update = flag.Bool("update", false, "rewrite golden files")

const sid chunkid.SessionID = "01HZX3J8Y2B4C6D8E0F2G4H6J8"

var (
	whisper  = domain.Engine{ID: "device.whisper", Version: "w1", Location: domain.LocationDevice, Priority: domain.PriorityDeviceWhisper}
	platform = domain.Engine{ID: "device.apple.speech", Version: "p1", Location: domain.LocationDevice, Priority: domain.PriorityDevicePlatform}
)

func open(t *testing.T) *sqlite.Index {
	t.Helper()
	x, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "earshot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := x.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := x.CreateSession(t.Context(), domain.Session{ID: sid, DeviceID: "d", StartedAtMs: 1000, Format: domain.Format{SampleRate: 16000, Channels: 1}, Codec: ingest.CodecWAV}); err != nil {
		t.Fatal(err)
	}
	return x
}

func chunk(seq int, sharing bool) domain.Chunk {
	return domain.Chunk{
		ID:          chunkid.ID{Session: sid, Seq: seq},
		StartedAtMs: 1000 + int64(seq)*30_000,
		DurationMs:  30_000,
		Size:        100,
		SHA256:      sha256.Sum256([]byte{byte(seq)}),
		Codec:       ingest.CodecWAV,
		Sharing:     sharing,
		State:       domain.StateRecorded,
	}
}

// TestSchemaGolden locks the migrated schema. A schema change shows up as a
// golden diff in review; regenerate with go test ./driver/sqlite -update.
func TestSchemaGolden(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema.db")
	x, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := rdb.Open(t.Context(), "sqlite:"+path, sqliteDriver())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := rdb.All[string](t.Context(), db,
		`SELECT type || ' ' || name || char(10) || COALESCE(sql, '') FROM sqlite_schema
		 WHERE name NOT LIKE 'sqlite_%' AND name NOT LIKE 'rdb_%' AND name NOT LIKE 'transcript_segments_fts_%'
		 ORDER BY type, name`)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(rows, "\n\n") + "\n"
	golden := filepath.Join("testdata", "schema.golden")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("schema differs from %s; rerun with -update and review the diff.\n%s", golden, got)
	}
}

func TestOpenFails(t *testing.T) {
	if _, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "missing", "dir", "x.db")); err == nil {
		t.Fatal("Open in a missing directory succeeded")
	}
	// A file that is not a database fails migration.
	bad := filepath.Join(t.TempDir(), "bad.db")
	if err := os.WriteFile(bad, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.Open(t.Context(), bad); err == nil {
		t.Fatal("Open of a non-database succeeded")
	}
}

func TestSessions(t *testing.T) {
	x := open(t)
	ctx := t.Context()
	if err := x.EndSession(ctx, sid, 5000); err != nil {
		t.Fatal(err)
	}
	if err := x.EndSession(ctx, "01HZX3J8Y2B4C6D8E0F2G4H6J9", 5000); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("EndSession(missing) = %v", err)
	}
	if err := x.CreateSession(ctx, domain.Session{ID: sid}); !errors.Is(err, rdb.ErrUniqueViolation) {
		t.Fatalf("duplicate session err = %v", err)
	}
}

func TestUploadLifecycle(t *testing.T) {
	x := open(t)
	ctx := t.Context()
	for i, sharing := range []bool{true, false, true} {
		if err := x.AddChunk(ctx, chunk(i, sharing), nil); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := x.DueUploads(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 || jobs[0].Chunk != chunk(0, true) || jobs[1].Chunk.ID.Seq != 2 {
		t.Fatalf("DueUploads = %+v", jobs)
	}
	if err := x.DeferUpload(ctx, chunk(0, true).ID, 500, "offline"); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := x.DueUploads(ctx, 499, 10); len(jobs) != 1 || jobs[0].Chunk.ID.Seq != 2 {
		t.Fatalf("deferred job still due: %+v", jobs)
	}
	if jobs, _ := x.DueUploads(ctx, 500, 1); len(jobs) != 1 || jobs[0].Attempts != 1 {
		t.Fatalf("DueUploads after backoff = %+v", jobs)
	}
	if err := x.MarkUploaded(ctx, chunk(0, true).ID, 9000); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := x.DueUploads(ctx, 1<<40, 10); len(jobs) != 1 {
		t.Fatalf("acked chunk still queued: %+v", jobs)
	}
	missing := chunkid.ID{Session: sid, Seq: 50}
	if err := x.MarkUploaded(ctx, missing, 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("MarkUploaded(missing) = %v", err)
	}
	if err := x.DeferUpload(ctx, missing, 1, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("DeferUpload(missing) = %v", err)
	}
	if err := x.AddChunk(ctx, chunk(0, true), nil); !errors.Is(err, rdb.ErrUniqueViolation) {
		t.Fatalf("duplicate chunk err = %v", err)
	}
}

func TestRetentionCandidatesExcludeUnacked(t *testing.T) {
	x := open(t)
	ctx := t.Context()
	for i, sharing := range []bool{false, true, true} {
		if err := x.AddChunk(ctx, chunk(i, sharing), nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := x.MarkUploaded(ctx, chunk(2, true).ID, 1); err != nil {
		t.Fatal(err)
	}
	got, err := x.RetentionCandidates(ctx, 1<<40, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID.Seq != 0 || got[1].ID.Seq != 2 || got[1].State != domain.StateAcked || got[1].AckedAtMs != 1 {
		t.Fatalf("candidates = %+v", got)
	}
	if got, _ := x.RetentionCandidates(ctx, chunk(0, false).EndedAtMs()-1, 10); len(got) != 0 {
		t.Fatalf("candidates before cutoff = %+v", got)
	}
	if err := x.DeleteChunk(ctx, chunk(0, false).ID); err != nil {
		t.Fatal(err)
	}
	if err := x.DeleteChunk(ctx, chunk(0, false).ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete = %v", err)
	}
}

func TestTranscriptsManyPerChunkAndPreferred(t *testing.T) {
	x := open(t)
	ctx := t.Context()
	for _, e := range []domain.Engine{platform, whisper, platform} {
		if err := x.RegisterEngine(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	c := chunk(0, false)
	if err := x.AddChunk(ctx, c, []domain.EngineID{platform.ID, whisper.ID}); err != nil {
		t.Fatal(err)
	}
	jobs, err := x.PendingTranscripts(ctx, 0, 10)
	if err != nil || len(jobs) != 2 || jobs[0].Engine != platform.ID || jobs[1].Engine != whisper.ID || jobs[0].Chunk != c {
		t.Fatalf("PendingTranscripts = %+v, %v", jobs, err)
	}
	if err := x.DeferTranscript(ctx, c.ID, whisper.ID, 100, "busy"); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := x.PendingTranscripts(ctx, 99, 10); len(jobs) != 1 {
		t.Fatalf("deferred transcript still due: %+v", jobs)
	}
	save := func(e domain.Engine, text string) {
		t.Helper()
		err := x.SaveTranscript(ctx, domain.Transcript{
			ChunkID: c.ID, Engine: e.ID, EngineVersion: e.Version, Language: "en", Text: text,
			Segments: []domain.Segment{{StartMs: 0, EndMs: 900, Text: text, Confidence: 0.9}},
		}, 2000)
		if err != nil {
			t.Fatal(err)
		}
	}
	save(platform, "coffee with sam")
	hits, err := x.Search(ctx, "coffee", 10)
	if err != nil || len(hits) != 1 || hits[0].Text != "coffee with sam" || hits[0].ChunkID != c.ID || hits[0].EndMs != 900 {
		t.Fatalf("Search before whisper = %+v, %v", hits, err)
	}
	save(whisper, "coffee with sam at noon")
	hits, err = x.Search(ctx, "coffee", 10)
	if err != nil || len(hits) != 1 || hits[0].Text != "coffee with sam at noon" {
		t.Fatalf("device whisper must win: %+v, %v", hits, err)
	}
	if err := x.SaveTranscript(ctx, domain.Transcript{ChunkID: c.ID, Engine: whisper.ID}, 1); !errors.Is(err, rdb.ErrNotFound) {
		t.Fatalf("saving without a pending job = %v", err)
	}
	if err := x.DeferTranscript(ctx, c.ID, whisper.ID, 1, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("DeferTranscript(done) = %v", err)
	}
	if err := x.AddChunk(ctx, chunk(1, false), []domain.EngineID{"device.unregistered"}); !errors.Is(err, rdb.ErrForeignKeyViolation) {
		t.Fatalf("unregistered engine err = %v", err)
	}
	if err := x.DeleteChunk(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if hits, err := x.Search(ctx, "coffee", 10); err != nil || len(hits) != 0 {
		t.Fatalf("deleted chunk still searchable: %+v, %v", hits, err)
	}
}

func TestSegmentInsertFailureRollsBack(t *testing.T) {
	x := open(t)
	ctx := t.Context()
	if err := x.RegisterEngine(ctx, platform); err != nil {
		t.Fatal(err)
	}
	c := chunk(0, false)
	if err := x.AddChunk(ctx, c, []domain.EngineID{platform.ID}); err != nil {
		t.Fatal(err)
	}
	bad := domain.Transcript{ChunkID: c.ID, Engine: platform.ID, Segments: []domain.Segment{{Text: "a"}, {Text: strings.Repeat("x", 10)}}}
	// Duplicate segment indexes cannot happen through the API, so force a
	// constraint failure with an invalid engine instead.
	bad.Engine = "device.other"
	if err := x.SaveTranscript(ctx, bad, 1); err == nil {
		t.Fatal("SaveTranscript for another engine succeeded")
	}
	if jobs, _ := x.PendingTranscripts(ctx, 0, 10); len(jobs) != 1 {
		t.Fatalf("pending job lost after failure: %+v", jobs)
	}
}

func TestSearchQueries(t *testing.T) {
	x := open(t)
	if hits, err := x.Search(t.Context(), "   ", 10); err != nil || hits != nil {
		t.Fatalf("blank search = %v, %v", hits, err)
	}
	// FTS5 syntax in user input is matched as text, never parsed.
	for _, q := range []string{`"`, `a OR`, `NEAR(`, `*`, `col:x`} {
		if _, err := x.Search(t.Context(), q, 10); err != nil {
			t.Errorf("Search(%q) = %v", q, err)
		}
	}
}

func TestClosedIndexFails(t *testing.T) {
	x, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c := chunk(0, true)
	checks := map[string]error{
		"CreateSession":       x.CreateSession(ctx, domain.Session{ID: sid}),
		"EndSession":          x.EndSession(ctx, sid, 1),
		"AddChunk":            x.AddChunk(ctx, c, nil),
		"MarkUploaded":        x.MarkUploaded(ctx, c.ID, 1),
		"DeferUpload":         x.DeferUpload(ctx, c.ID, 1, ""),
		"DeleteChunk":         x.DeleteChunk(ctx, c.ID),
		"RegisterEngine":      x.RegisterEngine(ctx, platform),
		"SaveTranscript":      x.SaveTranscript(ctx, domain.Transcript{ChunkID: c.ID}, 1),
		"DeferTranscript":     x.DeferTranscript(ctx, c.ID, platform.ID, 1, ""),
		"DueUploads":          second(x.DueUploads(ctx, 0, 1)),
		"RetentionCandidates": second(x.RetentionCandidates(ctx, 0, 1)),
		"PendingTranscripts":  second(x.PendingTranscripts(ctx, 0, 1)),
		"Search":              second(x.Search(ctx, "q", 1)),
	}
	for name, err := range checks {
		if err == nil {
			t.Errorf("%s on a closed index succeeded", name)
		}
	}
}

func second[T any](_ T, err error) error { return err }

// TestCorruptRowsFail covers rows that bypass the API: a malformed chunk
// ID or digest must surface as an error, never as a wrong chunk.
func TestCorruptRowsFail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	x, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	ctx := t.Context()
	if err := x.CreateSession(ctx, domain.Session{ID: sid, Format: domain.Format{SampleRate: 16000, Channels: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := x.RegisterEngine(ctx, platform); err != nil {
		t.Fatal(err)
	}
	if err := x.AddChunk(ctx, chunk(0, true), []domain.EngineID{platform.ID}); err != nil {
		t.Fatal(err)
	}
	if err := x.SaveTranscript(ctx, domain.Transcript{ChunkID: chunk(0, true).ID, Engine: platform.ID, Segments: []domain.Segment{{Text: "hello"}}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := x.AddChunk(ctx, chunk(1, true), []domain.EngineID{platform.ID}); err != nil {
		t.Fatal(err)
	}
	db, err := rdb.Open(ctx, "sqlite:"+path, sqliteDriver())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range []string{
		`PRAGMA foreign_keys = OFF`,
		`UPDATE chunks SET sha256 = x'00' WHERE seq = 1`,
		`UPDATE chunks SET id = 'corrupt', state = 'acked' WHERE seq = 0`,
		`UPDATE transcripts SET chunk_id = 'corrupt' WHERE chunk_id LIKE '%-00000000'`,
		`UPDATE upload_jobs SET chunk_id = 'corrupt' WHERE chunk_id LIKE '%-00000000'`,
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := x.DueUploads(ctx, 0, 10); err == nil {
		t.Error("DueUploads returned a corrupt chunk")
	}
	if _, err := x.RetentionCandidates(ctx, 1<<40, 1); err == nil {
		t.Error("RetentionCandidates returned a corrupt id")
	}
	if _, err := x.PendingTranscripts(ctx, 0, 10); err == nil {
		t.Error("PendingTranscripts returned a corrupt digest")
	}
	if _, err := x.Search(ctx, "hello", 10); err == nil {
		t.Error("Search returned a corrupt id")
	}
}

// TestWriteConflictsRollBack plants orphan rows the API never writes, so the
// second statement of each transaction fails and the first must roll back.
func TestWriteConflictsRollBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	x, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	ctx := t.Context()
	if err := x.CreateSession(ctx, domain.Session{ID: sid, Format: domain.Format{SampleRate: 16000, Channels: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := x.RegisterEngine(ctx, platform); err != nil {
		t.Fatal(err)
	}
	db, err := rdb.Open(ctx, "sqlite:"+path, sqliteDriver(), rdb.WithConnInit("PRAGMA foreign_keys = OFF"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range []string{
		`INSERT INTO upload_jobs (chunk_id, next_attempt_ms) VALUES ('` + chunk(0, true).ID.String() + `', 0)`,
		`INSERT INTO transcript_segments (transcript_id, idx, start_ms, end_ms, text) VALUES (1, 0, 0, 0, 'orphan')`,
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := x.AddChunk(ctx, chunk(0, true), nil); !errors.Is(err, rdb.ErrUniqueViolation) {
		t.Fatalf("AddChunk over an orphan job = %v", err)
	}
	if got, _ := x.RetentionCandidates(ctx, 1<<40, 10); len(got) != 0 {
		t.Fatalf("failed AddChunk left a chunk: %+v", got)
	}
	if err := x.AddChunk(ctx, chunk(1, false), []domain.EngineID{platform.ID}); err != nil {
		t.Fatal(err)
	}
	err = x.SaveTranscript(ctx, domain.Transcript{ChunkID: chunk(1, false).ID, Engine: platform.ID, Segments: []domain.Segment{{Text: "x"}}}, 1)
	if !errors.Is(err, rdb.ErrUniqueViolation) {
		t.Fatalf("SaveTranscript over an orphan segment = %v", err)
	}
	if jobs, _ := x.PendingTranscripts(ctx, 0, 10); len(jobs) != 1 {
		t.Fatalf("failed SaveTranscript lost the pending job: %+v", jobs)
	}
}

func TestOpenFailsOnConflictingSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	db, err := rdb.Open(t.Context(), "sqlite:"+path, sqliteDriver())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), `CREATE TABLE sessions (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.Open(t.Context(), path); err == nil {
		t.Fatal("Open over a conflicting schema succeeded")
	}
}
