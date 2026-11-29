package earshot

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

type fakeHost struct {
	mu     sync.Mutex
	events []string
}

func (h *fakeHost) OnEvent(eventJSON string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, eventJSON)
}

type speech struct{}

func (speech) EngineID() string      { return "device.test.speech" }
func (speech) EngineVersion() string { return "1" }
func (speech) TranscribeWAV(string) (string, error) {
	return `{"text":"","segments":[]}`, nil
}

func config(t *testing.T) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"data_dir": t.TempDir(), "device_id": "dev-1", "server_url": "",
		"auth_token": "", "sample_rate": 16000, "channels": 1, "sharing": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestEngineLifecycle drives every bound method the way the native bridge
// does.
func TestEngineLifecycle(t *testing.T) {
	h := &fakeHost{}
	e, err := NewEngine(config(t), h)
	if err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		name string
		run  func() error
	}{
		{"RegisterTranscriber", func() error { return e.RegisterTranscriber(speech{}) }},
		{"SetSharing", func() error { return e.SetSharing(false) }},
		{"Start", e.Start},
		{"PushPCM", func() error { return e.PushPCM(make([]byte, 32000)) }},
		{"InterruptionBegan", e.InterruptionBegan},
		{"InterruptionEnded", e.InterruptionEnded},
		{"Stop", e.Stop},
		{"Close", e.Close},
	}
	for _, s := range steps {
		if err := s.run(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.events) == 0 || !strings.Contains(h.events[0], `"kind":"chunk_saved"`) {
		t.Fatalf("events = %v", h.events)
	}
}

func TestSearchAndErrors(t *testing.T) {
	if _, err := NewEngine("{", &fakeHost{}); err == nil {
		t.Fatal("malformed config accepted")
	}
	e, err := NewEngine(config(t), &fakeHost{})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	got, err := e.Search("anything", 10)
	if err != nil || got != "[]" {
		t.Fatalf("Search = %q, %v", got, err)
	}
}
