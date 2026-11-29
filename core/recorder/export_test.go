package recorder

// SetSeq moves the active session's next sequence number, so tests can
// reach the chunk ID limit without recording for decades.
func (r *Recorder) SetSeq(seq int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active.seq = seq
}
