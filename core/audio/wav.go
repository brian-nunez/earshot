package audio

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/domain"
)

// HeaderSize is the size of the canonical RIFF/WAVE header WAV writes.
const HeaderSize = 44

// WAV encodes PCM chunks as RIFF/WAVE files. It implements port.Encoder.
type WAV struct{}

// Codec returns ingest.CodecWAV.
func (WAV) Codec() ingest.Codec {
	return ingest.CodecWAV
}

// Encode wraps pcm in a canonical WAV header for format f.
func (WAV) Encode(pcm []byte, f domain.Format) ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	if len(pcm)%f.FrameBytes() != 0 || len(pcm) > math.MaxInt32-HeaderSize {
		return nil, fmt.Errorf("%w: %d bytes is not whole frames", domain.ErrInvalidFormat, len(pcm))
	}
	return Wrap(pcm, f), nil
}

// Wrap returns pcm in a canonical WAV header for f. The caller guarantees
// that f is valid and pcm holds whole frames, under 2 GiB, as chunker
// output does; Encode checks both.
func Wrap(pcm []byte, f domain.Format) []byte {
	out := make([]byte, HeaderSize, HeaderSize+len(pcm))
	le := binary.LittleEndian
	copy(out[0:], "RIFF")
	le.PutUint32(out[4:], u32(36+len(pcm)))
	copy(out[8:], "WAVEfmt ")
	le.PutUint32(out[16:], 16)
	le.PutUint16(out[20:], 1)
	le.PutUint16(out[22:], u16(f.Channels))
	le.PutUint32(out[24:], u32(f.SampleRate))
	le.PutUint32(out[28:], u32(f.SampleRate*f.FrameBytes()))
	le.PutUint16(out[32:], u16(f.FrameBytes()))
	le.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	le.PutUint32(out[40:], u32(len(pcm)))
	return append(out, pcm...)
}

// u32 converts a header field, saturating out-of-range values. Wrap's
// contract keeps every field in range.
func u32(n int) uint32 {
	if n < 0 || uint64(n) > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(n)
}

// u16 converts a header field, saturating out-of-range values.
func u16(n int) uint16 {
	if n < 0 || n > math.MaxUint16 {
		return math.MaxUint16
	}
	return uint16(n)
}
