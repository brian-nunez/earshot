-- Device index: sessions, chunks, upload jobs, and transcripts. Audio lives
-- in the spool; rows here describe it. Deleting a chunk cascades to its
-- jobs, transcripts, and segments.

CREATE TABLE sessions (
  id            TEXT PRIMARY KEY,
  device_id     TEXT NOT NULL,
  started_at_ms INTEGER NOT NULL,
  ended_at_ms   INTEGER,
  sample_rate   INTEGER NOT NULL,
  channels      INTEGER NOT NULL,
  codec         TEXT NOT NULL
);

CREATE TABLE chunks (
  id            TEXT PRIMARY KEY,
  session_id    TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  seq           INTEGER NOT NULL,
  started_at_ms INTEGER NOT NULL,
  duration_ms   INTEGER NOT NULL,
  byte_size     INTEGER NOT NULL,
  sha256        BLOB NOT NULL,
  codec         TEXT NOT NULL,
  sharing       INTEGER NOT NULL CHECK (sharing IN (0, 1)),
  state         TEXT NOT NULL CHECK (state IN ('recorded', 'acked')),
  acked_at_ms   INTEGER,
  UNIQUE (session_id, seq)
);
CREATE INDEX chunks_retention ON chunks(started_at_ms, state, sharing);

CREATE TABLE upload_jobs (
  chunk_id        TEXT PRIMARY KEY REFERENCES chunks(id) ON DELETE CASCADE,
  attempts        INTEGER NOT NULL DEFAULT 0,
  next_attempt_ms INTEGER NOT NULL,
  last_error      TEXT
);
CREATE INDEX upload_jobs_due ON upload_jobs(next_attempt_ms);

-- Engines rank by priority, lowest first: device whisper (100s), device
-- platform recognizer (200s), server engines (300s). New engines are rows,
-- not schema changes.
CREATE TABLE transcription_engines (
  id       TEXT PRIMARY KEY,
  version  TEXT NOT NULL DEFAULT '',
  location TEXT NOT NULL CHECK (location IN ('device', 'server')),
  priority INTEGER NOT NULL,
  enabled  INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1))
);

-- Many transcripts per chunk: one per engine, engine version, and model.
-- A pending row is a transcription job; it becomes the transcript when done.
CREATE TABLE transcripts (
  id              INTEGER PRIMARY KEY,
  chunk_id        TEXT NOT NULL REFERENCES chunks(id) ON DELETE CASCADE,
  engine_id       TEXT NOT NULL REFERENCES transcription_engines(id),
  engine_version  TEXT NOT NULL DEFAULT '',
  model           TEXT NOT NULL DEFAULT '',
  language        TEXT NOT NULL DEFAULT '',
  status          TEXT NOT NULL CHECK (status IN ('pending', 'done', 'failed')),
  attempts        INTEGER NOT NULL DEFAULT 0,
  next_attempt_ms INTEGER NOT NULL DEFAULT 0,
  error           TEXT NOT NULL DEFAULT '',
  text            TEXT NOT NULL DEFAULT '',
  created_at_ms   INTEGER NOT NULL,
  completed_at_ms INTEGER,
  UNIQUE (chunk_id, engine_id, engine_version, model)
);
CREATE INDEX transcripts_pending ON transcripts(status, next_attempt_ms);

-- An explicit INTEGER PRIMARY KEY keeps the full-text index's rowids
-- stable across VACUUM.
CREATE TABLE transcript_segments (
  id            INTEGER PRIMARY KEY,
  transcript_id INTEGER NOT NULL REFERENCES transcripts(id) ON DELETE CASCADE,
  idx           INTEGER NOT NULL,
  start_ms      INTEGER NOT NULL,
  end_ms        INTEGER NOT NULL,
  text          TEXT NOT NULL,
  confidence    REAL NOT NULL DEFAULT 0,
  UNIQUE (transcript_id, idx)
);

CREATE VIRTUAL TABLE transcript_segments_fts USING fts5(
  text,
  content = 'transcript_segments',
  content_rowid = 'id'
);

-- rdb:begin-statement
CREATE TRIGGER transcript_segments_ai AFTER INSERT ON transcript_segments BEGIN
  INSERT INTO transcript_segments_fts (rowid, text) VALUES (new.id, new.text);
END;
-- rdb:end-statement

-- rdb:begin-statement
CREATE TRIGGER transcript_segments_ad AFTER DELETE ON transcript_segments BEGIN
  INSERT INTO transcript_segments_fts (transcript_segments_fts, rowid, text)
  VALUES ('delete', old.id, old.text);
END;
-- rdb:end-statement

-- The transcript search and the UI show per chunk: lowest engine priority
-- wins, then the newest.
CREATE VIEW preferred_transcripts AS
SELECT id, chunk_id, engine_id, engine_version, model, language, text
FROM (
  SELECT t.*, ROW_NUMBER() OVER (
    PARTITION BY t.chunk_id
    ORDER BY e.priority, t.completed_at_ms DESC, t.id DESC
  ) AS rank
  FROM transcripts t
  JOIN transcription_engines e ON e.id = t.engine_id
  WHERE t.status = 'done' AND e.enabled = 1
)
WHERE rank = 1;
