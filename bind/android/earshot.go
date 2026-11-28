package earshot

import "github.com/brian-nunez/earshot/adapter/host"

// Host receives engine events as JSON. The Kotlin bridge implements it.
type Host interface {
	OnEvent(eventJSON string)
}

// Transcriber is an on-device speech recognizer, such as SpeechRecognizer,
// implemented by the Kotlin bridge. TranscribeWAV blocks until the
// transcript JSON is ready.
type Transcriber interface {
	EngineID() string
	EngineVersion() string
	TranscribeWAV(path string) (string, error)
}

// Engine records, stores, uploads, and transcribes audio chunks.
type Engine struct {
	e *host.Engine
}

// NewEngine creates an engine from configuration JSON:
// {"data_dir","device_id","server_url","auth_token","sample_rate","channels","sharing"}.
func NewEngine(configJSON string, h Host) (*Engine, error) {
	e, err := host.New(configJSON, h)
	if err != nil {
		return nil, err
	}
	return &Engine{e: e}, nil
}

// RegisterTranscriber adds an on-device speech recognizer.
func (e *Engine) RegisterTranscriber(t Transcriber) error {
	return e.e.RegisterTranscriber(t)
}

// Start begins a recording session.
func (e *Engine) Start() error {
	return e.e.Start()
}

// PushPCM appends interleaved signed 16-bit little-endian PCM.
func (e *Engine) PushPCM(pcm []byte) error {
	return e.e.PushPCM(pcm)
}

// Stop ends the session.
func (e *Engine) Stop() error {
	return e.e.Stop()
}

// SetSharing turns data sharing on or off for new chunks.
func (e *Engine) SetSharing(enabled bool) error {
	return e.e.SetSharing(enabled)
}

// Search returns transcript matches as a JSON array.
func (e *Engine) Search(query string, limit int) (string, error) {
	return e.e.Search(query, limit)
}

// Close releases the engine.
func (e *Engine) Close() error {
	return e.e.Close()
}

// AudioFocusLost handles AUDIOFOCUS_LOSS and AUDIOFOCUS_LOSS_TRANSIENT,
// such as an incoming call.
func (e *Engine) AudioFocusLost() error {
	return e.e.Pause()
}

// AudioFocusGained handles AUDIOFOCUS_GAIN after a loss.
func (e *Engine) AudioFocusGained() error {
	return e.e.Resume()
}
