package chunker

import (
	"fmt"
	"time"

	"github.com/brian-nunez/earshot/core/domain"
)

// Chunker splits a PCM stream into fixed-size chunks.
type Chunker struct {
	size int
	buf  []byte
}

// New returns a Chunker that emits chunks of length d in format f. It fails
// when f is invalid or d holds less than one frame.
func New(f domain.Format, d time.Duration) (*Chunker, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	size := f.BytesFor(d)
	if size <= 0 {
		return nil, fmt.Errorf("%w: chunk duration %s holds no frames", domain.ErrInvalidFormat, d)
	}
	return &Chunker{size: size, buf: make([]byte, 0, size)}, nil
}

// Push appends pcm to the stream and returns every chunk it completes, in
// order. Each returned chunk is a fresh slice of exactly the chunk size.
// pcm may end mid-frame; the remainder carries into the next Push.
func (c *Chunker) Push(pcm []byte) [][]byte {
	var out [][]byte
	for len(pcm) > 0 {
		n := min(c.size-len(c.buf), len(pcm))
		c.buf = append(c.buf, pcm[:n]...)
		pcm = pcm[n:]
		if len(c.buf) == c.size {
			out = append(out, c.buf)
			c.buf = make([]byte, 0, c.size)
		}
	}
	return out
}

// Flush returns the buffered partial chunk, trimmed to whole frames of f,
// and resets the Chunker. It returns nil when no whole frame is buffered.
func (c *Chunker) Flush(f domain.Format) []byte {
	whole := len(c.buf) - len(c.buf)%f.FrameBytes()
	rest := c.buf[:whole]
	c.buf = make([]byte, 0, c.size)
	if whole == 0 {
		return nil
	}
	return rest
}

// Buffered reports how many bytes wait for the next chunk boundary.
func (c *Chunker) Buffered() int {
	return len(c.buf)
}
