package retention_test

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/brian-nunez/earshot/core/domain"
	"github.com/brian-nunez/earshot/core/retention"
)

var now = time.UnixMilli(1_700_000_000_000)

func chunk(endedAgo time.Duration, sharing bool, state domain.ChunkState) domain.Chunk {
	return domain.Chunk{
		StartedAtMs: now.Add(-endedAgo).UnixMilli() - 30_000,
		DurationMs:  30_000,
		Sharing:     sharing,
		State:       state,
	}
}

func TestDeletable(t *testing.T) {
	p := retention.Policy{Window: retention.DefaultWindow}
	cases := []struct {
		name string
		c    domain.Chunk
		want bool
	}{
		{"recent sharing-off chunk stays", chunk(29*time.Minute, false, domain.StateRecorded), false},
		{"expired sharing-off chunk goes", chunk(30*time.Minute, false, domain.StateRecorded), true},
		{"expired unacked chunk stays", chunk(time.Hour, true, domain.StateRecorded), false},
		{"expired acked chunk goes", chunk(31*time.Minute, true, domain.StateAcked), true},
		{"recent acked chunk stays", chunk(time.Minute, true, domain.StateAcked), false},
	}
	for _, c := range cases {
		if got := p.Deletable(c.c, now); got != c.want {
			t.Errorf("%s: Deletable = %v, want %v", c.name, got, c.want)
		}
	}
	if p.Cutoff(now) != now.Add(-30*time.Minute).UnixMilli() {
		t.Fatal("Cutoff is not now minus the window")
	}
}

// TestNeverDeletesUnackedSharedChunks checks the outage guarantee across
// random chunks: an unacked chunk captured with sharing on is never
// deletable, and every other chunk is deletable exactly when it is older
// than the window.
func TestNeverDeletesUnackedSharedChunks(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	p := retention.Policy{Window: time.Duration(1+rng.IntN(60)) * time.Minute}
	for range 10_000 {
		state := domain.StateRecorded
		if rng.IntN(2) == 0 {
			state = domain.StateAcked
		}
		c := chunk(time.Duration(rng.Int64N(int64(3*time.Hour))), rng.IntN(2) == 0, state)
		got := p.Deletable(c, now)
		old := c.EndedAtMs() <= p.Cutoff(now)
		switch {
		case c.Sharing && state == domain.StateRecorded && got:
			t.Fatalf("deleted unacked shared chunk %+v", c)
		case (!c.Sharing || state == domain.StateAcked) && got != old:
			t.Fatalf("chunk %+v: Deletable = %v, old = %v", c, got, old)
		}
	}
}
