package chunker_test

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/brian-nunez/earshot/core/chunker"
	"github.com/brian-nunez/earshot/core/domain"
)

var mono8k = domain.Format{SampleRate: 8000, Channels: 1}

func TestNewRejectsInvalid(t *testing.T) {
	if _, err := chunker.New(domain.Format{}, time.Second); !errors.Is(err, domain.ErrInvalidFormat) {
		t.Fatalf("invalid format err = %v", err)
	}
	if _, err := chunker.New(mono8k, time.Microsecond); !errors.Is(err, domain.ErrInvalidFormat) {
		t.Fatalf("empty chunk err = %v", err)
	}
}

func TestPushEmitsExactChunks(t *testing.T) {
	c, err := chunker.New(mono8k, 10*time.Millisecond) // 160 bytes
	if err != nil {
		t.Fatal(err)
	}
	if out := c.Push(make([]byte, 100)); len(out) != 0 || c.Buffered() != 100 {
		t.Fatalf("partial push emitted %d chunks, buffered %d", len(out), c.Buffered())
	}
	out := c.Push(make([]byte, 400))
	if len(out) != 3 || c.Buffered() != 20 {
		t.Fatalf("emitted %d chunks, buffered %d; want 3 and 20", len(out), c.Buffered())
	}
	for _, chunk := range out {
		if len(chunk) != 160 {
			t.Fatalf("chunk size %d", len(chunk))
		}
	}
}

func TestFlushTrimsPartialFrame(t *testing.T) {
	stereo := domain.Format{SampleRate: 8000, Channels: 2}
	c, err := chunker.New(stereo, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.Push([]byte{1, 2, 3, 4, 5, 6})
	if got := c.Flush(stereo); !bytes.Equal(got, []byte{1, 2, 3, 4}) {
		t.Fatalf("Flush = %v", got)
	}
	if c.Buffered() != 0 || c.Flush(stereo) != nil {
		t.Fatal("Flush did not reset the buffer")
	}
	c.Push([]byte{9})
	if c.Flush(stereo) != nil {
		t.Fatal("Flush of less than a frame must return nil")
	}
}

// TestGaplessInvariant checks, across random push sizes, that the chunks
// concatenate to exactly the input, with no gap, duplicate, or reorder.
func TestGaplessInvariant(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for trial := range 200 {
		c, err := chunker.New(mono8k, time.Duration(1+rng.IntN(50))*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		var in, out bytes.Buffer
		for range rng.IntN(40) {
			p := make([]byte, rng.IntN(500))
			for i := range p {
				p[i] = byte(rng.Uint32())
			}
			in.Write(p)
			for _, chunk := range c.Push(p) {
				out.Write(chunk)
			}
		}
		out.Write(c.Flush(mono8k))
		want := in.Bytes()[:in.Len()-in.Len()%mono8k.FrameBytes()]
		if !bytes.Equal(out.Bytes(), want) {
			t.Fatalf("trial %d: output %d bytes differs from input %d bytes", trial, out.Len(), len(want))
		}
	}
}

// FuzzChunker checks the gapless invariant on arbitrary input splits.
func FuzzChunker(f *testing.F) {
	f.Add([]byte("abcdefghij"), uint8(3))
	f.Add([]byte{}, uint8(0))
	f.Fuzz(func(t *testing.T, data []byte, split uint8) {
		c, err := chunker.New(mono8k, time.Millisecond) // 16 bytes
		if err != nil {
			t.Fatal(err)
		}
		step := int(split) + 1
		var out bytes.Buffer
		for i := 0; i < len(data); i += step {
			for _, chunk := range c.Push(data[i:min(i+step, len(data))]) {
				out.Write(chunk)
			}
		}
		out.Write(c.Flush(mono8k))
		if want := data[:len(data)-len(data)%2]; !bytes.Equal(out.Bytes(), want) {
			t.Fatalf("output %x, want %x", out.Bytes(), want)
		}
	})
}
