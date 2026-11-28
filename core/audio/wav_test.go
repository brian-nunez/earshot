package audio_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/audio"
	"github.com/brian-nunez/earshot/core/domain"
)

func TestWAVHeader(t *testing.T) {
	f := domain.Format{SampleRate: 16000, Channels: 2}
	pcm := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	out, err := audio.WAV{}.Encode(pcm, f)
	if err != nil {
		t.Fatal(err)
	}
	if (audio.WAV{}).Codec() != ingest.CodecWAV {
		t.Fatal("codec is not wav")
	}
	le := binary.LittleEndian
	checks := []struct {
		name string
		ok   bool
	}{
		{"RIFF", string(out[0:4]) == "RIFF"},
		{"size", le.Uint32(out[4:]) == uint32(36+len(pcm))},
		{"WAVE fmt", string(out[8:16]) == "WAVEfmt "},
		{"pcm", le.Uint16(out[20:]) == 1},
		{"channels", le.Uint16(out[22:]) == 2},
		{"rate", le.Uint32(out[24:]) == 16000},
		{"byte rate", le.Uint32(out[28:]) == 64000},
		{"align", le.Uint16(out[32:]) == 4},
		{"bits", le.Uint16(out[34:]) == 16},
		{"data", string(out[36:40]) == "data"},
		{"data size", le.Uint32(out[40:]) == uint32(len(pcm))},
		{"payload", bytes.Equal(out[44:], pcm)},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("header field %s is wrong", c.name)
		}
	}
}

func TestWAVRejectsBadInput(t *testing.T) {
	if _, err := (audio.WAV{}).Encode([]byte{1, 2}, domain.Format{}); !errors.Is(err, domain.ErrInvalidFormat) {
		t.Fatalf("invalid format err = %v", err)
	}
	if _, err := (audio.WAV{}).Encode([]byte{1, 2, 3}, domain.Format{SampleRate: 16000, Channels: 1}); !errors.Is(err, domain.ErrInvalidFormat) {
		t.Fatalf("partial frame err = %v", err)
	}
}

func TestHeaderFieldsSaturate(t *testing.T) {
	if audio.U32(-1) != math.MaxUint32 || audio.U32(7) != 7 {
		t.Fatal("u32 does not saturate")
	}
	// Only a 64-bit int can exceed the field; coverage runs on 64-bit.
	if big := math.MaxInt; uint64(big) > math.MaxUint32 && audio.U32(big) != math.MaxUint32 {
		t.Fatal("u32 does not saturate large values")
	}
	if audio.U32(0) != 0 || audio.U16(0) != 0 || audio.U16(math.MaxUint16) != math.MaxUint16 || audio.U16(math.MaxUint16+1) != math.MaxUint16 {
		t.Fatal("boundary values are wrong")
	}
	if limit := uint64(math.MaxUint32); uint64(math.MaxInt) > limit && audio.U32(int(limit)) != math.MaxUint32 {
		t.Fatal("u32 changed the largest field value")
	}
	if audio.U16(-1) != 1<<16-1 || audio.U16(1<<17) != 1<<16-1 || audio.U16(7) != 7 {
		t.Fatal("u16 does not saturate")
	}
}
