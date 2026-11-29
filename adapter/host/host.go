package host

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/audio"
	"github.com/brian-nunez/earshot/core/domain"
	"github.com/brian-nunez/earshot/core/port"
	"github.com/brian-nunez/earshot/core/recorder"
	"github.com/brian-nunez/earshot/driver/fsspool"
	"github.com/brian-nunez/earshot/driver/httpupload"
	"github.com/brian-nunez/earshot/driver/sqlite"
	"github.com/brian-nunez/earshot/driver/transcribe/platform"
)

// Tuning for the background jobs and uploads.
const (
	// TickInterval is how often uploads, transcription, and retention run.
	TickInterval = 15 * time.Second
	// UploadTimeout bounds one chunk upload.
	UploadTimeout = 60 * time.Second
	// maxSearchLimit bounds Search results.
	maxSearchLimit = 200
)

// tickInterval schedules background rounds. Tests shorten it.
var tickInterval = TickInterval

// Errors returned by the engine.
var (
	// ErrConfig reports an invalid configuration JSON.
	ErrConfig = errors.New("host: invalid configuration")
	// ErrClosed reports a call on an Engine after Close.
	ErrClosed = errors.New("host: engine closed")
	// ErrNoServer reports an upload attempted with no server configured.
	// Shared chunks wait on the device until a server is configured.
	ErrNoServer = errors.New("host: no server configured")
)

// Host receives events from the engine. The platform bridge implements it.
// OnEvent must return quickly; dispatch UI work to the main thread.
type Host interface {
	// OnEvent receives one event as JSON:
	// {"kind","chunk_id","message","at_ms"}.
	OnEvent(eventJSON string)
}

// Transcriber is a platform speech recognizer implemented by the bridge.
// See platform.Platform for the contract.
type Transcriber interface {
	EngineID() string
	EngineVersion() string
	TranscribeWAV(path string) (string, error)
}

// Config is the engine configuration the bridge passes as JSON. ServerURL
// may be empty: chunks then stay on the device, and shared chunks wait for a
// server to be configured.
type Config struct {
	DataDir    string `json:"data_dir"`
	DeviceID   string `json:"device_id"`
	ServerURL  string `json:"server_url"`
	AuthToken  string `json:"auth_token"`
	SampleRate int    `json:"sample_rate"`
	Channels   int    `json:"channels"`
	Sharing    bool   `json:"sharing"`
}

// parseConfig decodes and validates configuration JSON.
func parseConfig(raw string) (Config, error) {
	var c Config
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("%w: %w", ErrConfig, err)
	}
	if !filepath.IsAbs(c.DataDir) {
		return Config{}, fmt.Errorf("%w: data_dir must be absolute: %q", ErrConfig, c.DataDir)
	}
	if !ingest.ValidDeviceID(c.DeviceID) {
		return Config{}, fmt.Errorf("%w: device_id %q must be 1-128 of [A-Za-z0-9._-]", ErrConfig, c.DeviceID)
	}
	return c, nil
}

// event is the JSON form of domain.Event.
type event struct {
	Kind    domain.EventKind `json:"kind"`
	ChunkID string           `json:"chunk_id"`
	Message string           `json:"message"`
	AtMs    int64            `json:"at_ms"`
}

// hostEvents forwards core events to the Host as JSON.
type hostEvents struct{ host Host }

// Emit implements port.Events.
func (h hostEvents) Emit(e domain.Event) {
	// Marshaling a struct of strings and integers cannot fail.
	raw, _ := json.Marshal(event(e))
	h.host.OnEvent(string(raw))
}

// noServer is the uploader when no server URL is configured.
type noServer struct{}

// Upload implements port.Uploader.
func (noServer) Upload(context.Context, string, domain.Chunk, []byte) error {
	return ErrNoServer
}

// systemClock reads the wall clock.
type systemClock struct{}

// Now implements port.Clock.
func (systemClock) Now() time.Time { return time.Now() }

// Engine is the flat, binding-friendly face of the recorder. Every method
// is safe for concurrent use.
type Engine struct {
	rec     *recorder.Recorder
	clock   port.Clock
	index   *sqlite.Index
	spool   *fsspool.Spool
	tmpDir  string
	cancel  context.CancelFunc
	ctx     context.Context
	wg      sync.WaitGroup
	entropy io.Reader
	// nudge asks the background loop for an immediate round.
	nudge chan struct{}

	// life guards closed. Calls hold it for reading, so Close, which holds
	// it for writing, waits for calls in flight and blocks later ones.
	life   sync.RWMutex
	closed bool
}

// New builds an Engine from configuration JSON and starts its background
// jobs. The bridge calls Close when the engine is no longer needed.
func New(configJSON string, h Host) (*Engine, error) {
	cfg, err := parseConfig(configJSON)
	if err != nil {
		return nil, err
	}
	var uploader port.Uploader = noServer{}
	if cfg.ServerURL != "" {
		if uploader, err = httpupload.New(cfg.ServerURL, cfg.AuthToken, &http.Client{Timeout: UploadTimeout}); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{
		tmpDir: filepath.Join(cfg.DataDir, "tmp"), clock: systemClock{}, ctx: ctx, cancel: cancel,
		entropy: rand.Reader, nudge: make(chan struct{}, 1),
	}
	if err := e.open(ctx, cfg, uploader, h); err != nil {
		cancel()
		return nil, errors.Join(err, e.release())
	}
	e.wg.Go(func() { e.loop(ctx) })
	return e, nil
}

// loop runs a background round every tickInterval and whenever nudged,
// until ctx ends.
func (e *Engine) loop(ctx context.Context) {
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-e.nudge:
		}
		e.rec.Tick(ctx)
	}
}

// enter holds the engine open for one call and returns the function that
// ends it, or ErrClosed after Close.
func (e *Engine) enter() (func(), error) {
	e.life.RLock()
	if e.closed {
		e.life.RUnlock()
		return nil, ErrClosed
	}
	return e.life.RUnlock, nil
}

// open creates the drivers and the recorder.
func (e *Engine) open(ctx context.Context, cfg Config, uploader port.Uploader, h Host) error {
	var err error
	if e.spool, err = fsspool.Open(filepath.Join(cfg.DataDir, "spool")); err != nil {
		return err
	}
	if e.index, err = sqlite.Open(ctx, filepath.Join(cfg.DataDir, "earshot.db")); err != nil {
		return err
	}
	e.rec, err = recorder.New(recorder.Config{
		DeviceID: cfg.DeviceID,
		Format:   domain.Format{SampleRate: cfg.SampleRate, Channels: cfg.Channels},
	}, recorder.Deps{
		Clock:    e.clock,
		Encoder:  audio.WAV{},
		Spool:    e.spool,
		Index:    e.index,
		Uploader: uploader,
		Events:   hostEvents{host: h},
	})
	if err != nil {
		return err
	}
	e.rec.SetSharing(cfg.Sharing)
	return nil
}

// release closes whichever drivers are open.
func (e *Engine) release() error {
	var errs []error
	if e.index != nil {
		errs = append(errs, e.index.Close())
	}
	if e.spool != nil {
		errs = append(errs, e.spool.Close())
	}
	return errors.Join(errs...)
}

// RegisterTranscriber adds a platform speech recognizer.
func (e *Engine) RegisterTranscriber(t Transcriber) error {
	leave, err := e.enter()
	if err != nil {
		return err
	}
	defer leave()
	nt, err := platform.New(t, e.tmpDir)
	if err != nil {
		return err
	}
	return e.rec.RegisterTranscriber(e.ctx, nt)
}

// Start begins a new recording session.
func (e *Engine) Start() error {
	leave, err := e.enter()
	if err != nil {
		return err
	}
	defer leave()
	var entropy [10]byte
	if _, err := io.ReadFull(e.entropy, entropy[:]); err != nil {
		return err
	}
	id, err := chunkid.NewSessionID(e.clock.Now().UnixMilli(), entropy)
	if err != nil {
		return err
	}
	return e.rec.Start(e.ctx, id)
}

// PushPCM appends interleaved signed 16-bit little-endian PCM. Push about
// 100 ms at a time.
func (e *Engine) PushPCM(pcm []byte) error {
	leave, err := e.enter()
	if err != nil {
		return err
	}
	defer leave()
	return e.rec.Push(e.ctx, pcm)
}

// Stop ends the session, storing the partial chunk.
func (e *Engine) Stop() error {
	leave, err := e.enter()
	if err != nil {
		return err
	}
	defer leave()
	return e.rec.Stop(e.ctx)
}

// Pause stores the partial chunk at the start of an audio interruption.
func (e *Engine) Pause() error {
	leave, err := e.enter()
	if err != nil {
		return err
	}
	defer leave()
	return e.rec.Pause(e.ctx)
}

// Resume asks for one round of background jobs after an interruption ends,
// so chunks stored during the pause upload promptly. Recording resumes with
// the next PushPCM.
func (e *Engine) Resume() error {
	leave, err := e.enter()
	if err != nil {
		return err
	}
	defer leave()
	select {
	case e.nudge <- struct{}{}:
	default:
		// A round is already requested.
	}
	return nil
}

// SetSharing turns data sharing on or off for audio recorded from now on.
// A chunk that holds any audio recorded with sharing off stays private.
func (e *Engine) SetSharing(enabled bool) error {
	leave, err := e.enter()
	if err != nil {
		return err
	}
	defer leave()
	e.rec.SetSharing(enabled)
	return nil
}

// hit is the JSON form of a search result.
type hit struct {
	ChunkID     string `json:"chunk_id"`
	StartedAtMs int64  `json:"started_at_ms"`
	StartMs     int64  `json:"start_ms"`
	EndMs       int64  `json:"end_ms"`
	Text        string `json:"text"`
}

// Search returns up to limit transcript matches as a JSON array of
// {"chunk_id","started_at_ms","start_ms","end_ms","text"}.
func (e *Engine) Search(query string, limit int) (string, error) {
	leave, err := e.enter()
	if err != nil {
		return "", err
	}
	defer leave()
	limit = max(1, min(limit, maxSearchLimit))
	hits, err := e.rec.Search(e.ctx, query, limit)
	if err != nil {
		return "", err
	}
	out := make([]hit, 0, len(hits))
	for _, h := range hits {
		out = append(out, hit{ChunkID: h.ChunkID.String(), StartedAtMs: h.StartedAtMs, StartMs: h.StartMs, EndMs: h.EndMs, Text: h.Text})
	}
	// Marshaling a slice of strings and integers cannot fail.
	raw, _ := json.Marshal(out)
	return string(raw), nil
}

// Close stops the background jobs, ends any active session, and releases
// storage. Calling Close twice is safe.
func (e *Engine) Close() error {
	e.life.Lock()
	defer e.life.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true
	stopErr := e.rec.Stop(context.WithoutCancel(e.ctx))
	if errors.Is(stopErr, domain.ErrNotRecording) {
		stopErr = nil
	}
	e.cancel()
	e.wg.Wait()
	return errors.Join(stopErr, e.release())
}
