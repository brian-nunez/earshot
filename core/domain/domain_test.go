package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/domain"
)

func TestFormatValidate(t *testing.T) {
	for _, f := range []domain.Format{{SampleRate: 8000, Channels: 1}, {SampleRate: 48000, Channels: 2}} {
		if err := f.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v", f, err)
		}
	}
	for _, f := range []domain.Format{{}, {SampleRate: 7999, Channels: 1}, {SampleRate: 48001, Channels: 1}, {SampleRate: 16000}, {SampleRate: 16000, Channels: 3}} {
		if err := f.Validate(); !errors.Is(err, domain.ErrInvalidFormat) {
			t.Errorf("Validate(%+v) = %v, want ErrInvalidFormat", f, err)
		}
	}
}

func TestFormatSizes(t *testing.T) {
	f := domain.Format{SampleRate: 16000, Channels: 2}
	if f.FrameBytes() != 4 {
		t.Fatalf("FrameBytes = %d", f.FrameBytes())
	}
	if got := f.BytesFor(30 * time.Second); got != 16000*30*4 {
		t.Fatalf("BytesFor(30s) = %d", got)
	}
	if got := f.DurationMs(16000 * 4); got != 1000 {
		t.Fatalf("DurationMs(1s) = %d", got)
	}
	if got := f.DurationMs(5); got != 0 {
		t.Fatalf("DurationMs(partial frame) = %d", got)
	}
}

func TestChunkNames(t *testing.T) {
	id := chunkid.ID{Session: "01HZX3J8Y2B4C6D8E0F2G4H6J8", Seq: 1}
	wav := domain.Chunk{ID: id, StartedAtMs: 10, DurationMs: 5, Codec: ingest.CodecWAV}
	if wav.EndedAtMs() != 15 {
		t.Fatalf("EndedAtMs = %d", wav.EndedAtMs())
	}
	if wav.AudioName() != "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000001.wav" || wav.TranscriptionName() != wav.AudioName() {
		t.Fatalf("wav names = %q, %q", wav.AudioName(), wav.TranscriptionName())
	}
	opus := wav
	opus.Codec = ingest.CodecOpus
	if opus.AudioName() != "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000001.opus" ||
		opus.TranscriptionName() != "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000001.transcribe.wav" {
		t.Fatalf("opus names = %q, %q", opus.AudioName(), opus.TranscriptionName())
	}
}

func TestPriorityBandsOrderEngines(t *testing.T) {
	if domain.PriorityDeviceWhisper >= domain.PriorityDevicePlatform || domain.PriorityDevicePlatform >= domain.PriorityServer {
		t.Fatal("priority bands must rank device whisper, then platform, then server")
	}
}
