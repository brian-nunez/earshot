package recorder_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/audio"
	"github.com/brian-nunez/earshot/core/domain"
)

var errBoom = errors.New("boom")

// clock is a settable port.Clock.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// encoder is a port.Encoder with a selectable codec and failure.
type encoder struct {
	codec ingest.Codec
	err   error
}

func (e encoder) Codec() ingest.Codec { return e.codec }

func (e encoder) Encode(pcm []byte, f domain.Format) ([]byte, error) {
	if e.err != nil {
		return nil, e.err
	}
	if e.codec == ingest.CodecWAV {
		return audio.Wrap(pcm, f), nil
	}
	return append([]byte("opus:"), pcm...), nil
}

// spool is an in-memory port.Spool with per-operation failures keyed by a
// name suffix.
type spool struct {
	mu       sync.Mutex
	files    map[string][]byte
	writeErr map[string]error
	readErr  error
	rmErr    map[string]error
}

func newSpool() *spool {
	return &spool{files: map[string][]byte{}, writeErr: map[string]error{}, rmErr: map[string]error{}}
}

func suffixErr(m map[string]error, name string) error {
	for suffix, err := range m {
		if strings.HasSuffix(name, suffix) {
			return err
		}
	}
	return nil
}

func (s *spool) Write(name string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := suffixErr(s.writeErr, name); err != nil {
		return err
	}
	s.files[name] = slices.Clone(data)
	return nil
}

func (s *spool) Read(name string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readErr != nil {
		return nil, s.readErr
	}
	data, ok := s.files[name]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return data, nil
}

func (s *spool) Remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := suffixErr(s.rmErr, name); err != nil {
		return err
	}
	delete(s.files, name)
	return nil
}

func (s *spool) names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.files))
	for n := range s.files {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// row is one chunk in the fake index.
type row struct {
	chunk          domain.Chunk
	uploadPending  bool
	uploadAttempts int
	uploadNext     int64
	transcripts    map[domain.EngineID]*transcriptRow
}

type transcriptRow struct {
	pending  bool
	attempts int
	next     int64
	result   domain.Transcript
}

// index is an in-memory port.Index with the same semantics as the SQLite
// driver and injectable failures by method name.
type index struct {
	mu       sync.Mutex
	sessions map[chunkid.SessionID]domain.Session
	ended    map[chunkid.SessionID]int64
	rows     map[chunkid.ID]*row
	engines  map[domain.EngineID]domain.Engine
	errs     map[string]error
	// extraUploads are handed out by DueUploads regardless of state, to
	// test the recorder's own sharing guard.
	extraUploads []domain.UploadJob
	// deferredMissing records deferrals of jobs the index never held.
	deferredMissing []chunkid.ID
	hits            []domain.Hit
}

func newIndex() *index {
	return &index{
		sessions: map[chunkid.SessionID]domain.Session{},
		ended:    map[chunkid.SessionID]int64{},
		rows:     map[chunkid.ID]*row{},
		engines:  map[domain.EngineID]domain.Engine{},
		errs:     map[string]error{},
	}
}

func (x *index) fail(method string) error {
	return x.errs[method]
}

func (x *index) CreateSession(_ context.Context, s domain.Session) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("CreateSession"); err != nil {
		return err
	}
	x.sessions[s.ID] = s
	return nil
}

func (x *index) EndSession(_ context.Context, id chunkid.SessionID, endedAtMs int64) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("EndSession"); err != nil {
		return err
	}
	x.ended[id] = endedAtMs
	return nil
}

func (x *index) AddChunk(_ context.Context, c domain.Chunk, transcribe []domain.EngineID) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("AddChunk"); err != nil {
		return err
	}
	r := &row{chunk: c, uploadPending: c.Sharing, transcripts: map[domain.EngineID]*transcriptRow{}}
	for _, e := range transcribe {
		r.transcripts[e] = &transcriptRow{pending: true}
	}
	x.rows[c.ID] = r
	return nil
}

func (x *index) sorted() []*row {
	out := make([]*row, 0, len(x.rows))
	for _, r := range x.rows {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b *row) int { return strings.Compare(a.chunk.ID.String(), b.chunk.ID.String()) })
	return out
}

func (x *index) DueUploads(_ context.Context, nowMs int64, limit int) ([]domain.UploadJob, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("DueUploads"); err != nil {
		return nil, err
	}
	out := slices.Clone(x.extraUploads)
	for _, r := range x.sorted() {
		if r.uploadPending && r.uploadNext <= nowMs && len(out) < limit {
			out = append(out, domain.UploadJob{Chunk: r.chunk, Attempts: r.uploadAttempts})
		}
	}
	return out, nil
}

func (x *index) MarkUploaded(_ context.Context, id chunkid.ID, ackedAtMs int64) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("MarkUploaded"); err != nil {
		return err
	}
	r := x.rows[id]
	r.chunk.State, r.chunk.AckedAtMs, r.uploadPending = domain.StateAcked, ackedAtMs, false
	return nil
}

func (x *index) DeferUpload(_ context.Context, id chunkid.ID, nextAttemptMs int64, _ string) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("DeferUpload"); err != nil {
		return err
	}
	r, ok := x.rows[id]
	if !ok {
		x.deferredMissing = append(x.deferredMissing, id)
		return nil
	}
	r.uploadAttempts++
	r.uploadNext = nextAttemptMs
	return nil
}

func (x *index) RetentionCandidates(_ context.Context, cutoffMs int64, limit int) ([]domain.Chunk, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("RetentionCandidates"); err != nil {
		return nil, err
	}
	var out []domain.Chunk
	// Deliberately include unacked chunks: the recorder must filter them.
	for _, r := range x.sorted() {
		if r.chunk.EndedAtMs() <= cutoffMs && len(out) < limit {
			out = append(out, r.chunk)
		}
	}
	return out, nil
}

func (x *index) DeleteChunk(_ context.Context, id chunkid.ID) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("DeleteChunk"); err != nil {
		return err
	}
	delete(x.rows, id)
	return nil
}

func (x *index) RegisterEngine(_ context.Context, e domain.Engine) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("RegisterEngine"); err != nil {
		return err
	}
	x.engines[e.ID] = e
	return nil
}

func (x *index) PendingTranscripts(_ context.Context, nowMs int64, limit int) ([]domain.TranscriptJob, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("PendingTranscripts"); err != nil {
		return nil, err
	}
	var out []domain.TranscriptJob
	for _, r := range x.sorted() {
		for e, t := range r.transcripts {
			if t.pending && t.next <= nowMs && len(out) < limit {
				out = append(out, domain.TranscriptJob{Chunk: r.chunk, Engine: e, Attempts: t.attempts})
			}
		}
	}
	return out, nil
}

func (x *index) SaveTranscript(_ context.Context, t domain.Transcript, _ int64) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("SaveTranscript"); err != nil {
		return err
	}
	tr := x.rows[t.ChunkID].transcripts[t.Engine]
	tr.pending, tr.result = false, t
	return nil
}

func (x *index) DeferTranscript(_ context.Context, id chunkid.ID, engine domain.EngineID, nextAttemptMs int64, _ string) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("DeferTranscript"); err != nil {
		return err
	}
	tr := x.rows[id].transcripts[engine]
	tr.attempts++
	tr.next = nextAttemptMs
	return nil
}

func (x *index) Search(_ context.Context, _ string, limit int) ([]domain.Hit, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.fail("Search"); err != nil {
		return nil, err
	}
	return x.hits[:min(limit, len(x.hits))], nil
}

func (x *index) chunks() []domain.Chunk {
	x.mu.Lock()
	defer x.mu.Unlock()
	var out []domain.Chunk
	for _, r := range x.sorted() {
		out = append(out, r.chunk)
	}
	return out
}

// uploader records uploads and can fail. When gate is set, Upload signals
// entered and blocks until gate closes.
type uploader struct {
	mu      sync.Mutex
	err     error
	calls   []domain.Chunk
	audio   [][]byte
	gate    chan struct{}
	entered chan struct{}
}

func (u *uploader) Upload(_ context.Context, _ string, c domain.Chunk, data []byte) error {
	u.mu.Lock()
	u.calls = append(u.calls, c)
	u.audio = append(u.audio, data)
	gate, entered, err := u.gate, u.entered, u.err
	u.mu.Unlock()
	if gate != nil {
		entered <- struct{}{}
		<-gate
	}
	return err
}

func (u *uploader) uploaded() []domain.Chunk {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.calls)
}

// transcriber is a port.Transcriber returning a fixed result.
type transcriber struct {
	engine domain.Engine
	err    error
	got    [][]byte
}

func (t *transcriber) Engine() domain.Engine { return t.engine }

func (t *transcriber) Transcribe(_ context.Context, c domain.Chunk, wav []byte) (domain.Transcript, error) {
	t.got = append(t.got, wav)
	if t.err != nil {
		return domain.Transcript{}, t.err
	}
	return domain.Transcript{Text: "hello " + c.ID.String(), Segments: []domain.Segment{{StartMs: 0, EndMs: 10, Text: "hello"}}}, nil
}

// events records emitted events.
type events struct {
	mu  sync.Mutex
	all []domain.Event
}

func (e *events) Emit(ev domain.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.all = append(e.all, ev)
}

func (e *events) kinds() []domain.EventKind {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]domain.EventKind, 0, len(e.all))
	for _, ev := range e.all {
		out = append(out, ev.Kind)
	}
	return out
}
