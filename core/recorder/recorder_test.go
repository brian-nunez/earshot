package recorder_test

import (
	"bytes"
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/domain"
	"github.com/brian-nunez/earshot/core/port"
	"github.com/brian-nunez/earshot/core/recorder"
	"github.com/brian-nunez/earshot/core/retention"
)

const sid chunkid.SessionID = "01HZX3J8Y2B4C6D8E0F2G4H6J8"

var (
	mono8k   = domain.Format{SampleRate: 8000, Channels: 1}
	second   = mono8k.BytesFor(time.Second)
	t0       = time.UnixMilli(1_700_000_000_000)
	platform = domain.Engine{ID: "device.test.speech", Version: "1", Location: domain.LocationDevice, Priority: domain.PriorityDevicePlatform}
)

type harness struct {
	r     *recorder.Recorder
	clk   *clock
	spool *spool
	idx   *index
	up    *uploader
	ev    *events
}

func newHarness(t *testing.T, codec ingest.Codec) *harness {
	t.Helper()
	h := &harness{clk: &clock{now: t0}, spool: newSpool(), idx: newIndex(), up: &uploader{}, ev: &events{}}
	r, err := recorder.New(recorder.Config{
		DeviceID:      "device-1",
		Format:        mono8k,
		ChunkDuration: time.Second,
		BackoffBase:   time.Second,
		BackoffMax:    4 * time.Second,
	}, recorder.Deps{Clock: h.clk, Encoder: encoder{codec: codec}, Spool: h.spool, Index: h.idx, Uploader: h.up, Events: h.ev})
	if err != nil {
		t.Fatal(err)
	}
	h.r = r
	return h
}

func (h *harness) record(t *testing.T, pcm []byte) {
	t.Helper()
	ctx := t.Context()
	if err := h.r.Start(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if err := h.r.Push(ctx, pcm); err != nil {
		t.Fatal(err)
	}
	if err := h.r.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

func pcmOf(n int) []byte {
	p := make([]byte, n)
	for i := range p {
		p[i] = byte(i)
	}
	return p
}

func TestNewValidates(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	deps := recorder.Deps{Clock: h.clk, Encoder: encoder{}, Spool: h.spool, Index: h.idx, Uploader: h.up, Events: h.ev}
	if _, err := recorder.New(recorder.Config{DeviceID: "d", Format: mono8k}, recorder.Deps{}); !errors.Is(err, recorder.ErrConfig) {
		t.Fatalf("missing deps err = %v", err)
	}
	if _, err := recorder.New(recorder.Config{Format: mono8k}, deps); !errors.Is(err, recorder.ErrConfig) {
		t.Fatalf("missing device err = %v", err)
	}
	if _, err := recorder.New(recorder.Config{DeviceID: "d"}, deps); !errors.Is(err, domain.ErrInvalidFormat) {
		t.Fatalf("invalid format err = %v", err)
	}
	if _, err := recorder.New(recorder.Config{DeviceID: "d", Format: mono8k}, deps); err != nil {
		t.Fatalf("defaults: %v", err)
	}
}

func TestRecordsGaplessChunks(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	ctx := t.Context()
	if err := h.r.Start(ctx, sid); err != nil {
		t.Fatal(err)
	}
	in := pcmOf(5*second/2 + 1)
	rng := rand.New(rand.NewPCG(5, 6))
	for rest := in; len(rest) > 0; {
		n := min(len(rest), 1+rng.IntN(3000))
		if err := h.r.Push(ctx, rest[:n]); err != nil {
			t.Fatal(err)
		}
		rest = rest[n:]
	}
	if err := h.r.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	chunks := h.idx.chunks()
	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3", len(chunks))
	}
	var got bytes.Buffer
	next := t0.UnixMilli()
	for i, c := range chunks {
		if c.ID.Seq != i || c.StartedAtMs != next || !c.Sharing || c.State != domain.StateRecorded {
			t.Fatalf("chunk %d = %+v, want seq %d starting %d", i, c, i, next)
		}
		next = c.EndedAtMs()
		data, err := h.spool.Read(c.AudioName())
		if err != nil {
			t.Fatal(err)
		}
		got.Write(data[44:])
	}
	if want := in[:len(in)-1]; !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("stored audio differs from input")
	}
	if chunks[2].DurationMs != 500 {
		t.Fatalf("last chunk duration = %d", chunks[2].DurationMs)
	}
	if h.idx.ended[sid] != t0.UnixMilli() {
		t.Fatalf("session end = %d", h.idx.ended[sid])
	}
	if !slices.Equal(h.ev.kinds(), []domain.EventKind{domain.EventChunkSaved, domain.EventChunkSaved, domain.EventChunkSaved}) {
		t.Fatalf("events = %v", h.ev.kinds())
	}
}

func TestSessionStateErrors(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	ctx := t.Context()
	if err := h.r.Push(ctx, nil); !errors.Is(err, domain.ErrNotRecording) {
		t.Fatalf("Push err = %v", err)
	}
	if err := h.r.Pause(ctx); !errors.Is(err, domain.ErrNotRecording) {
		t.Fatalf("Pause err = %v", err)
	}
	if err := h.r.Stop(ctx); !errors.Is(err, domain.ErrNotRecording) {
		t.Fatalf("Stop err = %v", err)
	}
	if err := h.r.Start(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if err := h.r.Start(ctx, sid); !errors.Is(err, domain.ErrAlreadyRecording) {
		t.Fatalf("second Start err = %v", err)
	}
}

func TestStartErrors(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	h.idx.errs["CreateSession"] = errBoom
	if err := h.r.Start(t.Context(), sid); !errors.Is(err, errBoom) {
		t.Fatalf("Start err = %v", err)
	}
	r, err := recorder.New(recorder.Config{DeviceID: "d", Format: mono8k, ChunkDuration: time.Microsecond},
		recorder.Deps{Clock: h.clk, Encoder: encoder{}, Spool: h.spool, Index: newIndex(), Uploader: h.up, Events: h.ev})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(t.Context(), sid); !errors.Is(err, domain.ErrInvalidFormat) {
		t.Fatalf("Start with an empty chunk err = %v", err)
	}
}

func TestPauseRestartsChunkClock(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	ctx := t.Context()
	if err := h.r.Start(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if err := h.r.Push(ctx, pcmOf(second/2)); err != nil {
		t.Fatal(err)
	}
	if err := h.r.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	h.clk.advance(10 * time.Second)
	if err := h.r.Push(ctx, pcmOf(second)); err != nil {
		t.Fatal(err)
	}
	chunks := h.idx.chunks()
	if len(chunks) != 2 || chunks[0].DurationMs != 500 || chunks[1].StartedAtMs != t0.Add(10*time.Second).UnixMilli() {
		t.Fatalf("chunks = %+v", chunks)
	}
}

func TestStoreErrors(t *testing.T) {
	cases := map[string]func(h *harness){
		"encode":         func(h *harness) {},
		"write audio":    func(h *harness) { h.spool.writeErr[".opus"] = errBoom },
		"write wav":      func(h *harness) { h.spool.writeErr[".transcribe.wav"] = errBoom },
		"add chunk":      func(h *harness) { h.idx.errs["AddChunk"] = errBoom },
		"end session":    func(h *harness) { h.idx.errs["EndSession"] = errBoom },
		"flush on stop":  func(h *harness) { h.idx.errs["AddChunk"] = errBoom },
		"flush on pause": func(h *harness) { h.idx.errs["AddChunk"] = errBoom },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, ingest.CodecOpus)
			ctx := t.Context()
			if name == "encode" {
				r, err := recorder.New(recorder.Config{DeviceID: "d", Format: mono8k, ChunkDuration: time.Second},
					recorder.Deps{Clock: h.clk, Encoder: encoder{err: errBoom}, Spool: h.spool, Index: h.idx, Uploader: h.up, Events: h.ev})
				if err != nil {
					t.Fatal(err)
				}
				h.r = r
			}
			if err := h.r.RegisterTranscriber(ctx, &transcriber{engine: platform}); err != nil {
				t.Fatal(err)
			}
			h.r.SetSharing(false)
			if err := h.r.Start(ctx, sid); err != nil {
				t.Fatal(err)
			}
			setup(h)
			var err error
			switch name {
			case "end session":
				err = h.r.Stop(ctx)
			case "flush on stop":
				if err := h.r.Push(ctx, pcmOf(10)); err != nil {
					t.Fatal(err)
				}
				err = h.r.Stop(ctx)
			case "flush on pause":
				if err := h.r.Push(ctx, pcmOf(10)); err != nil {
					t.Fatal(err)
				}
				err = h.r.Pause(ctx)
			default:
				err = h.r.Push(ctx, pcmOf(second))
			}
			if !errors.Is(err, errBoom) {
				t.Fatalf("err = %v, want boom", err)
			}
		})
	}
}

func TestSyncUploadsAndAcks(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	h.record(t, pcmOf(2*second))
	n, err := h.r.SyncOnce(t.Context())
	if err != nil || n != 2 {
		t.Fatalf("SyncOnce = %d, %v", n, err)
	}
	for _, c := range h.idx.chunks() {
		if c.State != domain.StateAcked || c.AckedAtMs != t0.UnixMilli() {
			t.Fatalf("chunk not acked: %+v", c)
		}
	}
	if n, err := h.r.SyncOnce(t.Context()); n != 0 || err != nil {
		t.Fatalf("second SyncOnce = %d, %v", n, err)
	}
}

// TestSharingOffNeverUploads checks the privacy guarantee across random
// toggles of the sharing setting: no chunk captured with sharing off ever
// reaches the uploader, even when the index hands one out by mistake.
func TestSharingOffNeverUploads(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for trial := range 50 {
		h := newHarness(t, ingest.CodecWAV)
		ctx := t.Context()
		if err := h.r.Start(ctx, sid); err != nil {
			t.Fatal(err)
		}
		for range 1 + rng.IntN(10) {
			h.r.SetSharing(rng.IntN(2) == 0)
			if err := h.r.Push(ctx, pcmOf(rng.IntN(3*second))); err != nil {
				t.Fatal(err)
			}
		}
		if err := h.r.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		h.idx.extraUploads = []domain.UploadJob{{Chunk: domain.Chunk{ID: chunkid.ID{Session: sid, Seq: 99}, Sharing: false}}}
		if _, err := h.r.SyncOnce(ctx); err != nil {
			t.Fatal(err)
		}
		for _, c := range h.up.uploaded() {
			if !c.Sharing {
				t.Fatalf("trial %d uploaded sharing-off chunk %s", trial, c.ID)
			}
		}
	}
}

func TestSyncBacksOffFailedUploads(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	h.record(t, pcmOf(second))
	h.up.err = errBoom
	ctx := t.Context()
	for attempt, wait := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 4 * time.Second} {
		if n, err := h.r.SyncOnce(ctx); n != 0 || err != nil {
			t.Fatalf("attempt %d: SyncOnce = %d, %v", attempt, n, err)
		}
		calls := len(h.up.uploaded())
		h.clk.advance(wait - time.Millisecond)
		if _, err := h.r.SyncOnce(ctx); err != nil || len(h.up.uploaded()) != calls {
			t.Fatalf("attempt %d retried before its %s backoff", attempt, wait)
		}
		h.clk.advance(time.Millisecond)
	}
	h.up.err = nil
	if n, err := h.r.SyncOnce(ctx); n != 1 || err != nil {
		t.Fatalf("recovery SyncOnce = %d, %v", n, err)
	}
	if !slices.Contains(h.ev.kinds(), domain.EventError) || !slices.Contains(h.ev.kinds(), domain.EventChunkUploaded) {
		t.Fatalf("events = %v", h.ev.kinds())
	}
}

func TestSyncErrors(t *testing.T) {
	cases := map[string]func(h *harness) error{
		"due uploads": func(h *harness) error { h.idx.errs["DueUploads"] = errBoom; return errBoom },
		"defer": func(h *harness) error {
			h.up.err = errors.New("offline")
			h.idx.errs["DeferUpload"] = errBoom
			return errBoom
		},
		"mark": func(h *harness) error { h.idx.errs["MarkUploaded"] = errBoom; return errBoom },
		"defer private": func(h *harness) error {
			h.idx.extraUploads = []domain.UploadJob{{Chunk: domain.Chunk{ID: chunkid.ID{Session: sid, Seq: 99}}}}
			h.idx.errs["DeferUpload"] = errBoom
			return errBoom
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, ingest.CodecWAV)
			h.record(t, pcmOf(second))
			want := setup(h)
			if _, err := h.r.SyncOnce(t.Context()); !errors.Is(err, want) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	t.Run("spool read is retried", func(t *testing.T) {
		h := newHarness(t, ingest.CodecWAV)
		h.record(t, pcmOf(second))
		h.spool.readErr = errBoom
		if n, err := h.r.SyncOnce(t.Context()); n != 0 || err != nil || len(h.up.uploaded()) != 0 {
			t.Fatalf("SyncOnce = %d, %v", n, err)
		}
	})
	t.Run("canceled context", func(t *testing.T) {
		h := newHarness(t, ingest.CodecWAV)
		h.record(t, pcmOf(second))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := h.r.SyncOnce(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestDeviceTranscription(t *testing.T) {
	h := newHarness(t, ingest.CodecOpus)
	tr := &transcriber{engine: platform}
	ctx := t.Context()
	if err := h.r.RegisterTranscriber(ctx, tr); err != nil {
		t.Fatal(err)
	}
	h.r.SetSharing(false)
	h.record(t, pcmOf(second))
	if !slices.Contains(h.spool.names(), string(sid)+"-00000000.transcribe.wav") {
		t.Fatalf("spool = %v", h.spool.names())
	}
	n, err := h.r.TranscribeOnce(ctx)
	if err != nil || n != 1 {
		t.Fatalf("TranscribeOnce = %d, %v", n, err)
	}
	if string(tr.got[0][:4]) != "RIFF" {
		t.Fatal("transcriber did not receive WAV audio")
	}
	row := h.idx.rows[chunkid.ID{Session: sid, Seq: 0}].transcripts[platform.ID]
	if row.pending || row.result.Engine != platform.ID || row.result.ChunkID.Seq != 0 {
		t.Fatalf("transcript = %+v", row)
	}
	if len(h.up.uploaded()) != 0 {
		t.Fatal("sharing-off chunk was uploaded")
	}
}

func TestSharingOnSkipsDeviceTranscription(t *testing.T) {
	h := newHarness(t, ingest.CodecOpus)
	if err := h.r.RegisterTranscriber(t.Context(), &transcriber{engine: platform}); err != nil {
		t.Fatal(err)
	}
	h.record(t, pcmOf(second))
	if slices.Contains(h.spool.names(), string(sid)+"-00000000.transcribe.wav") {
		t.Fatal("sharing-on chunk wrote device transcription audio")
	}
}

func TestTranscribeErrors(t *testing.T) {
	cases := map[string]struct {
		setup func(h *harness, tr *transcriber)
		want  error
	}{
		"pending": {func(h *harness, _ *transcriber) { h.idx.errs["PendingTranscripts"] = errBoom }, errBoom},
		"save":    {func(h *harness, _ *transcriber) { h.idx.errs["SaveTranscript"] = errBoom }, errBoom},
		"defer": {func(h *harness, tr *transcriber) {
			tr.err = errors.New("busy")
			h.idx.errs["DeferTranscript"] = errBoom
		}, errBoom},
		"transient": {func(_ *harness, tr *transcriber) { tr.err = errors.New("busy") }, nil},
		"read":      {func(h *harness, _ *transcriber) { h.spool.readErr = errBoom }, nil},
		"unknown engine": {func(h *harness, _ *transcriber) {
			h.idx.rows[chunkid.ID{Session: sid, Seq: 0}].transcripts["device.ghost"] = &transcriptRow{pending: true}
			delete(h.idx.rows[chunkid.ID{Session: sid, Seq: 0}].transcripts, platform.ID)
		}, nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, ingest.CodecWAV)
			tr := &transcriber{engine: platform}
			if err := h.r.RegisterTranscriber(t.Context(), tr); err != nil {
				t.Fatal(err)
			}
			h.r.SetSharing(false)
			h.record(t, pcmOf(second))
			c.setup(h, tr)
			n, err := h.r.TranscribeOnce(t.Context())
			if !errors.Is(err, c.want) || n != 0 {
				t.Fatalf("TranscribeOnce = %d, %v; want %v", n, err, c.want)
			}
		})
	}
	t.Run("canceled context", func(t *testing.T) {
		h := newHarness(t, ingest.CodecWAV)
		if err := h.r.RegisterTranscriber(t.Context(), &transcriber{engine: platform}); err != nil {
			t.Fatal(err)
		}
		h.r.SetSharing(false)
		h.record(t, pcmOf(second))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := h.r.TranscribeOnce(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("register", func(t *testing.T) {
		h := newHarness(t, ingest.CodecWAV)
		h.idx.errs["RegisterEngine"] = errBoom
		if err := h.r.RegisterTranscriber(t.Context(), &transcriber{engine: platform}); !errors.Is(err, errBoom) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestSweepHonorsRetention(t *testing.T) {
	h := newHarness(t, ingest.CodecOpus)
	ctx := t.Context()
	if err := h.r.RegisterTranscriber(ctx, &transcriber{engine: platform}); err != nil {
		t.Fatal(err)
	}
	if err := h.r.Start(ctx, sid); err != nil {
		t.Fatal(err)
	}
	h.r.SetSharing(false)
	if err := h.r.Push(ctx, pcmOf(second)); err != nil { // chunk 0: private
		t.Fatal(err)
	}
	h.r.SetSharing(true)
	if err := h.r.Push(ctx, pcmOf(2*second)); err != nil { // chunks 1, 2: shared
		t.Fatal(err)
	}
	if err := h.r.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.idx.MarkUploaded(ctx, chunkid.ID{Session: sid, Seq: 1}, t0.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if n, err := h.r.SweepOnce(ctx); n != 0 || err != nil {
		t.Fatalf("early SweepOnce = %d, %v", n, err)
	}
	h.clk.advance(retention.DefaultWindow + 3*time.Second)
	if n, err := h.r.SweepOnce(ctx); n != 2 || err != nil {
		t.Fatalf("SweepOnce = %d, %v", n, err)
	}
	left := h.idx.chunks()
	if len(left) != 1 || left[0].ID.Seq != 2 {
		t.Fatalf("remaining = %+v, want only the unacked chunk 2", left)
	}
	if names := h.spool.names(); !slices.Equal(names, []string{string(sid) + "-00000002.opus"}) {
		t.Fatalf("spool = %v", names)
	}
}

func TestSweepErrors(t *testing.T) {
	cases := map[string]func(h *harness){
		"candidates":   func(h *harness) { h.idx.errs["RetentionCandidates"] = errBoom },
		"remove audio": func(h *harness) { h.spool.rmErr[".opus"] = errBoom },
		"remove wav":   func(h *harness) { h.spool.rmErr[".transcribe.wav"] = errBoom },
		"delete":       func(h *harness) { h.idx.errs["DeleteChunk"] = errBoom },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, ingest.CodecOpus)
			h.r.SetSharing(false)
			h.record(t, pcmOf(second))
			h.clk.advance(time.Hour)
			setup(h)
			if _, err := h.r.SweepOnce(t.Context()); !errors.Is(err, errBoom) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestSearchDelegates(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	h.idx.hits = []domain.Hit{{Text: "a"}, {Text: "b"}}
	got, err := h.r.Search(t.Context(), "q", 1)
	if err != nil || len(got) != 1 || got[0].Text != "a" {
		t.Fatalf("Search = %v, %v", got, err)
	}
}

// TestTickIsSingleFlight holds one round inside the uploader and checks a
// second Tick returns at once instead of running the same jobs again.
func TestTickIsSingleFlight(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	h.record(t, pcmOf(second))
	h.up.gate = make(chan struct{})
	h.up.entered = make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		h.r.Tick(t.Context())
		close(done)
	}()
	<-h.up.entered
	h.r.Tick(t.Context())
	if got := len(h.up.uploaded()); got != 1 {
		t.Fatalf("overlapping Tick uploaded %d times, want 1", got)
	}
	close(h.up.gate)
	<-done
}

// TestFailedStoreKeepsAudio checks that a chunk whose store fails is kept
// and stored later with its original sequence number and start time.
func TestFailedStoreKeepsAudio(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	ctx := t.Context()
	if err := h.r.Start(ctx, sid); err != nil {
		t.Fatal(err)
	}
	h.idx.errs["AddChunk"] = errBoom
	if err := h.r.Push(ctx, pcmOf(second)); !errors.Is(err, errBoom) {
		t.Fatalf("Push err = %v", err)
	}
	if err := h.r.Stop(ctx); !errors.Is(err, errBoom) {
		t.Fatalf("Stop err = %v", err)
	}
	delete(h.idx.errs, "AddChunk")
	h.clk.advance(time.Minute)
	if err := h.r.Push(ctx, pcmOf(second)); err != nil {
		t.Fatal(err)
	}
	if err := h.r.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	chunks := h.idx.chunks()
	if len(chunks) != 2 || chunks[0].StartedAtMs != t0.UnixMilli() || chunks[1].StartedAtMs != t0.Add(time.Second).UnixMilli() {
		t.Fatalf("chunks = %+v", chunks)
	}
}

// TestPendingCapDropsOldest checks that persistent storage failure bounds
// memory, reports each dropped chunk, and skips its sequence number.
func TestPendingCapDropsOldest(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	ctx := t.Context()
	if err := h.r.Start(ctx, sid); err != nil {
		t.Fatal(err)
	}
	h.idx.errs["AddChunk"] = errBoom
	if err := h.r.Push(ctx, pcmOf((recorder.MaxPendingChunks+2)*second)); !errors.Is(err, errBoom) {
		t.Fatalf("Push err = %v", err)
	}
	delete(h.idx.errs, "AddChunk")
	if err := h.r.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	chunks := h.idx.chunks()
	if len(chunks) != recorder.MaxPendingChunks || chunks[0].ID.Seq != 2 || chunks[0].StartedAtMs != t0.Add(2*time.Second).UnixMilli() {
		t.Fatalf("got %d chunks, first %+v", len(chunks), chunks[0])
	}
	if n := slices.Index(h.ev.kinds(), domain.EventError); n < 0 {
		t.Fatalf("no error event for dropped chunks: %v", h.ev.kinds())
	}
}

// TestSharingTurnedOnMidChunkStaysPrivate checks that a chunk holding any
// audio captured with sharing off is stored as private.
func TestSharingTurnedOnMidChunkStaysPrivate(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	ctx := t.Context()
	h.r.SetSharing(false)
	if err := h.r.Start(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if err := h.r.Push(ctx, pcmOf(second/2)); err != nil {
		t.Fatal(err)
	}
	h.r.SetSharing(true)
	if err := h.r.Push(ctx, pcmOf(second/2+second)); err != nil {
		t.Fatal(err)
	}
	h.r.SetSharing(false)
	if err := h.r.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	h.r.SetSharing(true)
	chunks := h.idx.chunks()
	if len(chunks) != 2 || chunks[0].Sharing || !chunks[1].Sharing {
		t.Fatalf("chunks = %+v, want private then shared", chunks)
	}
	if _, err := h.r.SyncOnce(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range h.up.uploaded() {
		if c.ID.Seq == 0 {
			t.Fatal("chunk with private audio was uploaded")
		}
	}
}

// TestSharingTurnedOffMidChunkIsPrivate checks the other direction.
func TestSharingTurnedOffMidChunkIsPrivate(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	ctx := t.Context()
	if err := h.r.Start(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if err := h.r.Push(ctx, pcmOf(second/2)); err != nil {
		t.Fatal(err)
	}
	h.r.SetSharing(false)
	h.r.SetSharing(true)
	if err := h.r.Push(ctx, pcmOf(second/2)); err != nil {
		t.Fatal(err)
	}
	if chunks := h.idx.chunks(); len(chunks) != 1 || chunks[0].Sharing {
		t.Fatalf("chunks = %+v, want one private chunk", chunks)
	}
}

func TestNewRejectsChunksOverServerLimits(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	deps := recorder.Deps{Clock: h.clk, Encoder: encoder{}, Spool: h.spool, Index: h.idx, Uploader: h.up, Events: h.ev}
	for _, c := range []recorder.Config{
		{DeviceID: "d", Format: mono8k, ChunkDuration: 6 * time.Minute},
		{DeviceID: "d", Format: domain.Format{SampleRate: 48000, Channels: 2}, ChunkDuration: time.Minute},
		// 8,388,576 bytes of PCM fits the body limit only without the WAV header.
		{DeviceID: "d", Format: domain.Format{SampleRate: 48000, Channels: 1}, ChunkDuration: 87381 * time.Millisecond},
	} {
		if _, err := recorder.New(c, deps); !errors.Is(err, recorder.ErrConfig) {
			t.Errorf("New(%+v) err = %v, want ErrConfig", c, err)
		}
	}
}

func TestTickReportsErrors(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	h.idx.errs["DueUploads"] = errBoom
	h.r.Tick(t.Context())
	if !slices.Equal(h.ev.kinds(), []domain.EventKind{domain.EventError}) {
		t.Fatalf("events = %v", h.ev.kinds())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h.r.Tick(ctx)
	if len(h.ev.kinds()) != 1 {
		t.Fatalf("canceled Tick emitted events: %v", h.ev.kinds())
	}
}

// Compile-time checks that the fakes satisfy the ports.
var (
	_ port.Index       = (*index)(nil)
	_ port.Spool       = (*spool)(nil)
	_ port.Uploader    = (*uploader)(nil)
	_ port.Transcriber = (*transcriber)(nil)
	_ port.Encoder     = encoder{}
	_ port.Events      = (*events)(nil)
	_ port.Clock       = (*clock)(nil)
)

func TestSequenceLimit(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	ctx := t.Context()
	if err := h.r.Start(ctx, sid); err != nil {
		t.Fatal(err)
	}
	h.r.SetSeq(chunkid.MaxSeq + 1)
	if err := h.r.Push(ctx, pcmOf(second)); !errors.Is(err, chunkid.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestTranscriptionBacksOff(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	tr := &transcriber{engine: platform, err: errors.New("busy")}
	ctx := t.Context()
	if err := h.r.RegisterTranscriber(ctx, tr); err != nil {
		t.Fatal(err)
	}
	h.r.SetSharing(false)
	h.record(t, pcmOf(second))
	for attempt, wait := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		if _, err := h.r.TranscribeOnce(ctx); err != nil {
			t.Fatal(err)
		}
		calls := len(tr.got)
		h.clk.advance(wait - time.Millisecond)
		if _, err := h.r.TranscribeOnce(ctx); err != nil || len(tr.got) != calls {
			t.Fatalf("attempt %d retried before its %s backoff", attempt, wait)
		}
		h.clk.advance(time.Millisecond)
	}
}

func TestNewAcceptsChunksAtServerLimits(t *testing.T) {
	h := newHarness(t, ingest.CodecWAV)
	deps := recorder.Deps{Clock: h.clk, Encoder: encoder{}, Spool: h.spool, Index: h.idx, Uploader: h.up, Events: h.ev}
	longest := time.Duration(ingest.MaxDurationMs) * time.Millisecond
	if _, err := recorder.New(recorder.Config{DeviceID: "d", Format: mono8k, ChunkDuration: longest}, deps); err != nil {
		t.Fatalf("New with the longest allowed chunk = %v", err)
	}
}
