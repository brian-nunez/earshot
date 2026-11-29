package platform_test

import (
	"testing"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/core/domain"
)

// FuzzTranscriberResult checks that any result the OS recognizer returns is
// either rejected or yields ordered, non-negative segments for the chunk.
func FuzzTranscriberResult(f *testing.F) {
	f.Add(good)
	f.Add(`{"segments":[{"start_ms":5,"end_ms":1}]}`)
	f.Add(`{"segments":null}`)
	f.Add(`{`)
	c := domain.Chunk{ID: chunkid.ID{Session: "01HZX3J8Y2B4C6D8E0F2G4H6J8", Seq: 1}}
	f.Fuzz(func(t *testing.T, result string) {
		tr := newTranscriber(t, &recognizer{id: "device.fuzz", result: result})
		got, err := tr.Transcribe(t.Context(), c, []byte("RIFF"))
		if err != nil {
			return
		}
		if got.ChunkID != c.ID || got.Engine != "device.fuzz" {
			t.Fatalf("transcript identity = %v/%v", got.ChunkID, got.Engine)
		}
		var prev int64
		for i, s := range got.Segments {
			if s.StartMs < 0 || s.EndMs < s.StartMs || s.StartMs < prev {
				t.Fatalf("segment %d accepted: %+v", i, s)
			}
			prev = s.StartMs
		}
	})
}
