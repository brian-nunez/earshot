package platform_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/core/domain"
	"github.com/brian-nunez/earshot/core/port"
	"github.com/brian-nunez/earshot/driver/transcribe/platform"
	"github.com/brian-nunez/earshot/driver/transcribe/transcribetest"
)

// recognizer is a fake OS recognizer that checks it receives a readable WAV.
type recognizer struct {
	id     string
	result string
	err    error
	paths  []string
}

func (p *recognizer) EngineID() string      { return p.id }
func (p *recognizer) EngineVersion() string { return "1.0" }

func (p *recognizer) TranscribeWAV(path string) (string, error) {
	p.paths = append(p.paths, path)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if string(data[:4]) != "RIFF" {
		return "", errors.New("not a wav file")
	}
	return p.result, p.err
}

const good = `{"language":"en","model":"m1","text":"hi there","segments":[{"start_ms":0,"end_ms":400,"text":"hi","confidence":0.9},{"start_ms":400,"end_ms":900,"text":"there","confidence":0.8}]}`

func newTranscriber(t *testing.T, p *recognizer) *platform.Transcriber {
	t.Helper()
	tr, err := platform.New(p, filepath.Join(t.TempDir(), "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestConformance(t *testing.T) {
	transcribetest.Run(t, func(t *testing.T) port.Transcriber {
		t.Helper()
		return newTranscriber(t, &recognizer{id: "device.fake.speech", result: good})
	})
}

func TestTranscribeMapsResult(t *testing.T) {
	p := &recognizer{id: "device.fake.speech", result: good}
	tr := newTranscriber(t, p)
	e := tr.Engine()
	if e.ID != "device.fake.speech" || e.Version != "1.0" || e.Location != domain.LocationDevice || e.Priority != domain.PriorityDevicePlatform {
		t.Fatalf("Engine = %+v", e)
	}
	c := domain.Chunk{ID: chunkid.ID{Session: "01HZX3J8Y2B4C6D8E0F2G4H6J8", Seq: 1}, DurationMs: 1000}
	got, err := tr.Transcribe(t.Context(), c, []byte("RIFF wav"))
	if err != nil {
		t.Fatal(err)
	}
	if got.ChunkID != c.ID || got.Engine != e.ID || got.EngineVersion != "1.0" || got.Model != "m1" || got.Language != "en" ||
		got.Text != "hi there" || len(got.Segments) != 2 || got.Segments[1].Confidence != 0.8 {
		t.Fatalf("transcript = %+v", got)
	}
	if _, err := os.Stat(p.paths[0]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary wav not removed: %v", err)
	}
}

func TestTranscribeRejectsBadResults(t *testing.T) {
	c := domain.Chunk{ID: chunkid.ID{Session: "01HZX3J8Y2B4C6D8E0F2G4H6J8", Seq: 1}}
	for name, result := range map[string]string{
		"malformed":    "{",
		"negative":     `{"segments":[{"start_ms":-1,"end_ms":1}]}`,
		"inverted":     `{"segments":[{"start_ms":5,"end_ms":1}]}`,
		"out of order": `{"segments":[{"start_ms":5,"end_ms":6},{"start_ms":1,"end_ms":2}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			tr := newTranscriber(t, &recognizer{id: "device.x", result: result})
			if _, err := tr.Transcribe(t.Context(), c, []byte("RIFF")); !errors.Is(err, platform.ErrResult) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestTranscribeFailures(t *testing.T) {
	c := domain.Chunk{ID: chunkid.ID{Session: "01HZX3J8Y2B4C6D8E0F2G4H6J8", Seq: 1}}
	boom := errors.New("recognizer busy")
	tr := newTranscriber(t, &recognizer{id: "device.x", err: boom})
	if _, err := tr.Transcribe(t.Context(), c, []byte("RIFF")); !errors.Is(err, boom) {
		t.Fatalf("platform error = %v", err)
	}
	if _, err := platform.New(&recognizer{}, t.TempDir()); !errors.Is(err, platform.ErrResult) {
		t.Fatalf("empty engine id err = %v", err)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := platform.New(&recognizer{id: "x"}, filepath.Join(file, "sub")); err == nil {
		t.Fatal("New under a file succeeded")
	}
	dir := filepath.Join(t.TempDir(), "gone")
	tr, err := platform.New(&recognizer{id: "x", result: good}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Transcribe(t.Context(), c, []byte("RIFF")); err == nil {
		t.Fatal("Transcribe into a removed directory succeeded")
	}
}

// remover deletes the WAV itself, so the driver's cleanup fails.
type remover struct{ recognizer }

func (r *remover) TranscribeWAV(path string) (string, error) {
	return good, os.Remove(path)
}

func TestCleanupFailureIsReported(t *testing.T) {
	tr, err := platform.New(&remover{recognizer{id: "device.x"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := domain.Chunk{ID: chunkid.ID{Session: "01HZX3J8Y2B4C6D8E0F2G4H6J8", Seq: 1}}
	if _, err := tr.Transcribe(t.Context(), c, []byte("RIFF")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v", err)
	}
}

// TestTranscriberResultContract decodes the bridges' transcriber result
// fixture, so a field the bridges send that Go ignores fails here.
func TestTranscriberResultContract(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "contract", "wire", "transcriber_result.json"))
	if err != nil {
		t.Fatal(err)
	}
	tr := newTranscriber(t, &recognizer{id: "device.contract", result: string(raw)})
	c := domain.Chunk{ID: chunkid.ID{Session: "01HZX3J8Y2B4C6D8E0F2G4H6J8", Seq: 0}, DurationMs: 30_000}
	got, err := tr.Transcribe(t.Context(), c, []byte("RIFF"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Language != "en" || got.Model != "on-device-1" || got.Text != "meet at the cafe at noon" ||
		len(got.Segments) != 2 || got.Segments[1].StartMs != 1200 || got.Segments[1].Confidence != 0.75 {
		t.Fatalf("decoded = %+v", got)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for name := range fields {
		switch name {
		case "language", "model", "text", "segments":
		default:
			t.Fatalf("fixture field %q is not decoded by Go", name)
		}
	}
}
