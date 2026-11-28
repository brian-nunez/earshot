package retention

import (
	"time"

	"github.com/brian-nunez/earshot/core/domain"
)

// DefaultWindow is how long a chunk stays on the device after its audio
// ends.
const DefaultWindow = 30 * time.Minute

// Policy decides when a chunk may leave the device's storage.
type Policy struct {
	// Window is how long a chunk stays after its audio ends.
	Window time.Duration
}

// Cutoff returns the latest audio end time, in Unix milliseconds, that is
// old enough to delete at now.
func (p Policy) Cutoff(now time.Time) int64 {
	return now.Add(-p.Window).UnixMilli()
}

// Deletable reports whether c may be deleted at now. A chunk is deletable
// once its audio ended at least Window ago and, when it was captured with
// sharing on, the server has acked it. A chunk waiting for upload is never
// deletable.
func (p Policy) Deletable(c domain.Chunk, now time.Time) bool {
	if c.EndedAtMs() > p.Cutoff(now) {
		return false
	}
	return !c.Sharing || c.State == domain.StateAcked
}
