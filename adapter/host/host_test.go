package host_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brian-nunez/earshot/adapter/host"
	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/domain"
)

// recorder collects events and lets tests wait for one.
type recorder struct {
	mu     sync.Mutex
	events []map[string]any
	notify chan struct{}
}

func newRecorder() *recorder { return &recorder{notify: make(chan struct{}, 100)} }

func (r *recorder) OnEvent(eventJSON string) {
	var ev map[string]any
	if err := json.Unmarshal([]byte(eventJSON), &ev); err != nil {
		panic(err)
	}
	r.mu.Lock()
	r.events = append(r.events, ev)
	r.mu.Unlock()
	r.notify <- struct{}{}
}

func (r *recorder) waitFor(t *testing.T, kind domain.EventKind) map[string]any {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		r.mu.Lock()
		for _, ev := range r.events {
			if ev["kind"] == string(kind) {
				r.mu.Unlock()
				return ev
			}
		}
		r.mu.Unlock()
		select {
		case <-r.notify:
		case <-deadline:
			t.Fatalf("no %s event; got %v", kind, r.events)
		}
	}
}

// speech is a fake platform recognizer.
type speech struct{}

func (speech) EngineID() string      { return "device.fake.speech" }
func (speech) EngineVersion() string { return "1" }
func (speech) TranscribeWAV(string) (string, error) {
	return `{"language":"en","text":"meet at the cafe","segments":[{"start_ms":0,"end_ms":800,"text":"meet at the cafe","confidence":0.9}]}`, nil
}

func config(t *testing.T, dir, server string, sharing bool) string {
	t.Helper()
	raw, err := json.Marshal(host.Config{DataDir: dir, DeviceID: "dev-1", ServerURL: server, AuthToken: "tok", SampleRate: 8000, Channels: 1, Sharing: sharing})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func ackServer(t *testing.T) (*httptest.Server, func() int) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		meta, err := ingest.Parse(r.URL.Path, r.Header)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		got = append(got, meta.ID.String())
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"chunk_id":%q}`, meta.ID.String())
	}))
	t.Cleanup(srv.Close)
	return srv, func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(got)
	}
}

func TestRecordUploadAndClose(t *testing.T) {
	srv, uploaded := ackServer(t)
	ev := newRecorder()
	e, err := host.New(config(t, t.TempDir(), srv.URL, true), ev)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	if err := e.PushPCM(make([]byte, 8000*2*31)); err != nil {
		t.Fatal(err)
	}
	saved := ev.waitFor(t, domain.EventChunkSaved)
	if !strings.HasSuffix(saved["chunk_id"].(string), "-00000000") {
		t.Fatalf("saved event = %v", saved)
	}
	if err := e.InterruptionCycle(); err != nil {
		t.Fatal(err)
	}
	ev.waitFor(t, domain.EventChunkUploaded)
	if uploaded() == 0 {
		t.Fatal("server received nothing")
	}
	if err := e.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	checks := map[string]error{
		"Resume":              e.Resume(),
		"Start":               e.Start(),
		"PushPCM":             e.PushPCM(nil),
		"Stop":                e.Stop(),
		"Pause":               e.Pause(),
		"SetSharing":          e.SetSharing(true),
		"RegisterTranscriber": e.RegisterTranscriber(speech{}),
	}
	_, checks["Search"] = e.Search("x", 1)
	for name, err := range checks {
		if !errors.Is(err, host.ErrClosed) {
			t.Errorf("%s after Close = %v, want ErrClosed", name, err)
		}
	}
}

func TestLocalOnlyTranscribesAndSearches(t *testing.T) {
	ev := newRecorder()
	e, err := host.New(config(t, t.TempDir(), "", false), ev)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.RegisterTranscriber(speech{}); err != nil {
		t.Fatal(err)
	}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	if err := e.PushPCM(make([]byte, 8000*2)); err != nil {
		t.Fatal(err)
	}
	if err := e.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := e.Resume(); err != nil {
		t.Fatal(err)
	}
	ev.waitFor(t, domain.EventTranscriptSaved)
	raw, err := e.Search("cafe", 0)
	if err != nil {
		t.Fatal(err)
	}
	var hits []map[string]any
	if err := json.Unmarshal([]byte(raw), &hits); err != nil || len(hits) != 1 || hits[0]["text"] != "meet at the cafe" {
		t.Fatalf("Search = %s, %v", raw, err)
	}
	if raw, err := e.Search("", 5); err != nil || raw != "[]" {
		t.Fatalf("empty Search = %s, %v", raw, err)
	}
}

func TestSharingToggleAndNoServer(t *testing.T) {
	ev := newRecorder()
	e, err := host.New(config(t, t.TempDir(), "", false), ev)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.SetSharing(true); err != nil {
		t.Fatal(err)
	}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	if err := e.PushPCM(make([]byte, 8000*2)); err != nil {
		t.Fatal(err)
	}
	if err := e.Pause(); err != nil {
		t.Fatal(err)
	}
	if err := e.Resume(); err != nil {
		t.Fatal(err)
	}
	got := ev.waitFor(t, domain.EventError)
	if !strings.Contains(got["message"].(string), host.ErrNoServer.Error()) {
		t.Fatalf("error event = %v", got)
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"not json":      "{",
		"unknown field": `{"data_dir":"` + dir + `","extra":1}`,
		"relative dir":  `{"data_dir":"rel","device_id":"d","sample_rate":8000,"channels":1}`,
		"bad device id": `{"data_dir":"` + dir + `","device_id":"a/b","sample_rate":8000,"channels":1}`,
	}
	for name, raw := range cases {
		if _, err := host.New(raw, newRecorder()); !errors.Is(err, host.ErrConfig) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := host.New(config(t, dir, "http://example.com", true), newRecorder()); err == nil {
		t.Error("plain http server accepted")
	}
	bad := config(t, dir, "", true)
	bad = strings.Replace(bad, `"sample_rate":8000`, `"sample_rate":0`, 1)
	if _, err := host.New(bad, newRecorder()); !errors.Is(err, domain.ErrInvalidFormat) {
		t.Errorf("bad format err = %v", err)
	}
}

func TestNewFailsOnUnusableDataDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := host.New(config(t, file, "", false), newRecorder()); err == nil {
		t.Fatal("data_dir under a file accepted")
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "earshot.db"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := host.New(config(t, dir, "", false), newRecorder()); err == nil {
		t.Fatal("database path that is a directory accepted")
	}
}

func TestRegisterTranscriberValidates(t *testing.T) {
	e, err := host.New(config(t, t.TempDir(), "", false), newRecorder())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.RegisterTranscriber(nameless{}); err == nil {
		t.Fatal("transcriber without an engine id accepted")
	}
}

type nameless struct{ speech }

func (nameless) EngineID() string { return "" }

func TestCloseReportsFlushFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("this test needs a non-root user to make the spool read-only")
	}
	dir := t.TempDir()
	e, err := host.New(config(t, dir, "", false), newRecorder())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	if err := e.PushPCM(make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	spool := filepath.Join(dir, "spool")
	if err := os.Chmod(spool, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(spool, 0o700) })
	if err := e.Close(); err == nil {
		t.Fatal("Close hid the failed flush")
	}
}

// TestBackgroundLoopTicks shortens the tick interval and checks the loop
// uploads without a Resume.
func TestBackgroundLoopTicks(t *testing.T) {
	restore := host.SetTickInterval(time.Millisecond)
	defer restore()
	srv, uploaded := ackServer(t)
	ev := newRecorder()
	e, err := host.New(config(t, t.TempDir(), srv.URL, true), ev)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	if err := e.PushPCM(make([]byte, 8000*2)); err != nil {
		t.Fatal(err)
	}
	if err := e.Stop(); err != nil {
		t.Fatal(err)
	}
	ev.waitFor(t, domain.EventChunkUploaded)
	if uploaded() == 0 {
		t.Fatal("loop never uploaded")
	}
}

// TestResumeCoalesces checks that repeated Resume calls never block.
func TestResumeCoalesces(t *testing.T) {
	e, err := host.New(config(t, t.TempDir(), "", false), newRecorder())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for range 10 {
		if err := e.Resume(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSearchReportsIndexFailure(t *testing.T) {
	e, err := host.New(config(t, t.TempDir(), "", false), newRecorder())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.BreakIndex(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Search("x", 1); err == nil {
		t.Fatal("Search over a closed index succeeded")
	}
	_ = e.Close()
}
