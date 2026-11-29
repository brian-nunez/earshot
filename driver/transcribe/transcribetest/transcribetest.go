package transcribetest

import (
	"context"
	"testing"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/audio"
	"github.com/brian-nunez/earshot/core/domain"
	"github.com/brian-nunez/earshot/core/port"
)

// Case is one conformance check, run as a subtest.
type Case struct {
	Name string
	Run  func(t *testing.T, tr port.Transcriber)
}

// Run checks that the Transcriber returned by newTranscriber meets the
// port.Transcriber contract. Each case gets a fresh Transcriber.
func Run(t *testing.T, newTranscriber func(t *testing.T) port.Transcriber) {
	t.Helper()
	for _, c := range Cases() {
		t.Run(c.Name, func(t *testing.T) {
			c.Run(t, newTranscriber(t))
		})
	}
}

// Cases returns the conformance checks.
func Cases() []Case {
	return []Case{
		{Name: "engine is well formed", Run: engineWellFormed},
		{Name: "engine is stable", Run: engineStable},
		{Name: "transcript describes the chunk", Run: transcriptDescribesChunk},
		{Name: "canceled context fails", Run: canceledContextFails},
	}
}

// band returns the priority band an engine location may use.
func band(e domain.Engine) (lo, hi int) {
	if e.Location == domain.LocationServer {
		return domain.PriorityServer, domain.PriorityServer + 99
	}
	return domain.PriorityDeviceWhisper, domain.PriorityDevicePlatform + 99
}

func engineWellFormed(t *testing.T, tr port.Transcriber) {
	e := tr.Engine()
	if e.ID == "" {
		t.Fatal("engine id is empty")
	}
	if e.Location != domain.LocationDevice && e.Location != domain.LocationServer {
		t.Fatalf("engine location = %q", e.Location)
	}
	if lo, hi := band(e); e.Priority < lo || e.Priority > hi {
		t.Fatalf("engine %s priority %d outside [%d, %d] for %s", e.ID, e.Priority, lo, hi, e.Location)
	}
}

func engineStable(t *testing.T, tr port.Transcriber) {
	if a, b := tr.Engine(), tr.Engine(); a != b {
		t.Fatalf("Engine() changed between calls: %+v then %+v", a, b)
	}
}

// sample returns a one-second silent chunk and its WAV encoding.
func sample(t *testing.T) (domain.Chunk, []byte) {
	t.Helper()
	f := domain.Format{SampleRate: 16000, Channels: 1}
	sid, err := chunkid.NewSessionID(1_700_000_000_000, [10]byte{1})
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]byte, f.BytesFor(1e9))
	wav, err := audio.WAV{}.Encode(pcm, f)
	if err != nil {
		t.Fatal(err)
	}
	c := domain.Chunk{
		ID:          chunkid.ID{Session: sid, Seq: 3},
		StartedAtMs: 1_700_000_000_000,
		DurationMs:  f.DurationMs(len(pcm)),
		Size:        int64(len(wav)),
		Codec:       ingest.CodecWAV,
		State:       domain.StateRecorded,
	}
	return c, wav
}

func transcriptDescribesChunk(t *testing.T, tr port.Transcriber) {
	c, wav := sample(t)
	got, err := tr.Transcribe(t.Context(), c, wav)
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if got.ChunkID != c.ID {
		t.Fatalf("transcript chunk = %v, want %v", got.ChunkID, c.ID)
	}
	if got.Engine != tr.Engine().ID {
		t.Fatalf("transcript engine = %q, want %q", got.Engine, tr.Engine().ID)
	}
	var prev int64
	for i, s := range got.Segments {
		if s.StartMs < prev || s.EndMs < s.StartMs || s.EndMs > c.DurationMs {
			t.Fatalf("segment %d spans %d..%d ms in a %d ms chunk after %d ms", i, s.StartMs, s.EndMs, c.DurationMs, prev)
		}
		prev = s.StartMs
	}
}

func canceledContextFails(t *testing.T, tr port.Transcriber) {
	c, wav := sample(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tr.Transcribe(ctx, c, wav); err == nil {
		t.Fatal("Transcribe with a canceled context succeeded")
	}
}
