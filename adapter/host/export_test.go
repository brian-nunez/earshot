package host

import (
	"errors"
	"io"
	"time"
)

// InterruptionCycle pauses and resumes, as an audio interruption does.
func (e *Engine) InterruptionCycle() error {
	return errors.Join(e.Pause(), e.Resume())
}

// SetEntropy replaces the session ID randomness source.
func (e *Engine) SetEntropy(r io.Reader) { e.entropy = r }

// fixedClock is a port.Clock stuck at one instant.
type fixedClock time.Time

// Now implements port.Clock.
func (c fixedClock) Now() time.Time { return time.Time(c) }

// SetClock replaces the clock used for session IDs.
func (e *Engine) SetClock(t time.Time) { e.clock = fixedClock(t) }

// SetTickInterval shortens the background loop for one test and returns
// the function that restores it. Tests that use it must not run in
// parallel.
func SetTickInterval(d time.Duration) func() {
	old := tickInterval
	tickInterval = d
	return func() { tickInterval = old }
}

// BreakIndex closes the index under a live engine, so index calls fail.
func (e *Engine) BreakIndex() error { return e.index.Close() }
