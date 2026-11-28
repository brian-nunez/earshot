-- Devices that have uploaded at least one chunk.
CREATE TABLE devices (
    id            text        PRIMARY KEY,
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at  timestamptz NOT NULL DEFAULT now()
);

-- One row per uploaded chunk. The raw audio lives in the object store at
-- bucket/object_key.
CREATE TABLE chunks (
    id            text        PRIMARY KEY,
    session_id    text        NOT NULL,
    seq           integer     NOT NULL CHECK (seq >= 0),
    device_id     text        NOT NULL REFERENCES devices (id),
    started_at_ms bigint      NOT NULL CHECK (started_at_ms >= 0),
    duration_ms   bigint      NOT NULL CHECK (duration_ms >= 0),
    codec         text        NOT NULL,
    byte_size     bigint      NOT NULL CHECK (byte_size >= 0),
    sha256        bytea       NOT NULL CHECK (octet_length(sha256) = 32),
    bucket        text        NOT NULL,
    object_key    text        NOT NULL,
    received_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (session_id, seq)
);

CREATE INDEX chunks_device_started ON chunks (device_id, started_at_ms);
CREATE INDEX chunks_started ON chunks (started_at_ms);

-- Transcription engines. Servers register theirs at startup. A lower
-- priority wins when a chunk has transcripts from several engines.
CREATE TABLE transcription_engines (
    id       text    PRIMARY KEY,
    location text    NOT NULL CHECK (location IN ('device', 'server')),
    priority integer NOT NULL,
    enabled  boolean NOT NULL DEFAULT true,
    config   jsonb   NOT NULL DEFAULT '{}'
);

-- Transcripts. A chunk holds one per engine, engine version, and model.
CREATE TABLE transcripts (
    id             bigint           GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    chunk_id       text             NOT NULL REFERENCES chunks (id) ON DELETE CASCADE,
    engine_id      text             NOT NULL REFERENCES transcription_engines (id),
    engine_version text             NOT NULL,
    model          text             NOT NULL DEFAULT '',
    language       text             NOT NULL DEFAULT '',
    text           text             NOT NULL,
    confidence     double precision NOT NULL DEFAULT 0,
    created_at     timestamptz      NOT NULL DEFAULT now(),
    UNIQUE (chunk_id, engine_id, engine_version, model)
);

CREATE INDEX transcripts_engine ON transcripts (engine_id);

-- Timed spans of a transcript. Offsets are relative to the chunk start.
CREATE TABLE transcript_segments (
    transcript_id bigint           NOT NULL REFERENCES transcripts (id) ON DELETE CASCADE,
    idx           integer          NOT NULL CHECK (idx >= 0),
    start_ms      bigint           NOT NULL,
    end_ms        bigint           NOT NULL,
    text          text             NOT NULL,
    confidence    double precision NOT NULL DEFAULT 0,
    speaker       text             NOT NULL DEFAULT '',
    PRIMARY KEY (transcript_id, idx)
);

CREATE INDEX transcript_segments_search ON transcript_segments
    USING GIN (to_tsvector('simple', text));

-- Transcription work, one row per chunk, engine, and model. Workers claim
-- due rows with FOR UPDATE SKIP LOCKED.
CREATE TABLE transcription_jobs (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    chunk_id        text        NOT NULL REFERENCES chunks (id) ON DELETE CASCADE,
    engine_id       text        NOT NULL REFERENCES transcription_engines (id),
    model           text        NOT NULL DEFAULT '',
    status          text        NOT NULL DEFAULT 'pending'
                                CHECK (status IN ('pending', 'running', 'done', 'failed')),
    attempts        integer     NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    locked_by       text,
    locked_until    timestamptz,
    last_error      text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (chunk_id, engine_id, model)
);

CREATE INDEX transcription_jobs_due ON transcription_jobs (next_attempt_at)
    WHERE status = 'pending';
CREATE INDEX transcription_jobs_lease ON transcription_jobs (locked_until)
    WHERE status = 'running';

-- The transcript each chunk shows: the lowest engine priority, then the
-- newest.
CREATE VIEW preferred_transcripts AS
SELECT DISTINCT ON (t.chunk_id)
    t.id,
    t.chunk_id,
    t.engine_id,
    t.engine_version,
    t.model,
    t.language,
    t.text,
    t.confidence,
    t.created_at,
    e.priority
FROM transcripts t
JOIN transcription_engines e ON e.id = t.engine_id
WHERE e.enabled
ORDER BY t.chunk_id, e.priority, t.created_at DESC, t.id DESC;
