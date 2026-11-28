package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/brian-nunez/earshot/core/domain"
)

// ErrResult reports a platform result that is not valid transcript JSON.
var ErrResult = errors.New("platform: invalid transcription result")

// Platform is a speech recognizer implemented by the OS bridge, such as
// Apple SpeechAnalyzer or the Android on-device recognizer.
type Platform interface {
	// EngineID names the engine, such as "device.apple.speech".
	EngineID() string
	// EngineVersion identifies the recognizer and model version.
	EngineVersion() string
	// TranscribeWAV transcribes the WAV file at path and returns the
	// result as JSON: {"language","model","text","segments":[{"start_ms",
	// "end_ms","text","confidence"}]}. It blocks until done.
	TranscribeWAV(path string) (string, error)
}

// result is the JSON a Platform returns.
type result struct {
	Language string           `json:"language"`
	Model    string           `json:"model"`
	Text     string           `json:"text"`
	Segments []domain.Segment `json:"segments"`
}

// Transcriber adapts a Platform to port.Transcriber.
type Transcriber struct {
	platform Platform
	dir      string
	engine   domain.Engine
}

// New returns a Transcriber for p in the platform priority band. dir holds
// the temporary WAV files the platform reads.
func New(p Platform, dir string) (*Transcriber, error) {
	if p.EngineID() == "" {
		return nil, fmt.Errorf("%w: empty engine id", ErrResult)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Transcriber{
		platform: p,
		dir:      dir,
		engine: domain.Engine{
			ID:       domain.EngineID(p.EngineID()),
			Version:  p.EngineVersion(),
			Location: domain.LocationDevice,
			Priority: domain.PriorityDevicePlatform,
		},
	}, nil
}

// Engine implements port.Transcriber.
func (t *Transcriber) Engine() domain.Engine {
	return t.engine
}

// Transcribe implements port.Transcriber. It writes wav to a temporary file,
// calls the platform, and removes the file. The platform call cannot be
// interrupted, so ctx is checked before it starts.
func (t *Transcriber) Transcribe(ctx context.Context, c domain.Chunk, wav []byte) (out domain.Transcript, err error) {
	if err := ctx.Err(); err != nil {
		return domain.Transcript{}, err
	}
	path := filepath.Join(t.dir, c.ID.String()+".wav")
	if err := os.WriteFile(path, wav, 0o600); err != nil {
		return domain.Transcript{}, err
	}
	defer func() {
		if rmErr := os.Remove(path); rmErr != nil {
			err = errors.Join(err, rmErr)
		}
	}()
	raw, err := t.platform.TranscribeWAV(path)
	if err != nil {
		return domain.Transcript{}, err
	}
	var r result
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return domain.Transcript{}, fmt.Errorf("%w: %w", ErrResult, err)
	}
	for i, s := range r.Segments {
		if s.StartMs < 0 || s.EndMs < s.StartMs || (i > 0 && s.StartMs < r.Segments[i-1].StartMs) {
			return domain.Transcript{}, fmt.Errorf("%w: segment %d spans %d..%d ms", ErrResult, i, s.StartMs, s.EndMs)
		}
	}
	return domain.Transcript{
		ChunkID:       c.ID,
		Engine:        t.engine.ID,
		EngineVersion: t.engine.Version,
		Model:         r.Model,
		Language:      r.Language,
		Text:          r.Text,
		Segments:      r.Segments,
	}, nil
}
