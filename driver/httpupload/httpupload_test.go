package httpupload_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/domain"
	"github.com/brian-nunez/earshot/driver/httpupload"
)

var audio = []byte("RIFF....")

func chunk() domain.Chunk {
	return domain.Chunk{
		ID:          chunkid.ID{Session: "01HZX3J8Y2B4C6D8E0F2G4H6J8", Seq: 4},
		StartedAtMs: 1_700_000_000_000,
		DurationMs:  30_000,
		SHA256:      sha256.Sum256(audio),
		Codec:       ingest.CodecWAV,
		Sharing:     true,
	}
}

func client() *http.Client { return &http.Client{Timeout: 5 * time.Second} }

func TestNewValidates(t *testing.T) {
	for _, u := range []string{"https://example.com", "https://example.com/base/", "http://localhost:8080", "http://127.0.0.1", "http://[::1]:1", "http://10.0.2.2:9000"} {
		if _, err := httpupload.New(u, "", client()); err != nil {
			t.Errorf("New(%q) = %v", u, err)
		}
	}
	for _, u := range []string{"http://example.com", "ftp://x", "https://", "::bad", "/relative"} {
		if _, err := httpupload.New(u, "", client()); !errors.Is(err, httpupload.ErrConfig) {
			t.Errorf("New(%q) err = %v, want ErrConfig", u, err)
		}
	}
	if _, err := httpupload.New("https://x", "", nil); !errors.Is(err, httpupload.ErrConfig) {
		t.Error("nil client accepted")
	}
	if _, err := httpupload.New("https://x", "", &http.Client{}); !errors.Is(err, httpupload.ErrConfig) {
		t.Error("client without timeout accepted")
	}
}

func TestUploadSendsContractRequest(t *testing.T) {
	c := chunk()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		meta, err := ingest.Parse(strings.TrimPrefix(r.URL.Path, "/base"), r.Header)
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method != http.MethodPut, err != nil, r.Header.Get("Authorization") != "Bearer tok",
			meta.DeviceID != "dev", meta.ID != c.ID, meta.SHA256 != sha256.Sum256(body), string(body) != string(audio):
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"chunk_id":"`+c.ID.String()+`","duplicate":false}`)
	}))
	defer srv.Close()
	u, err := httpupload.New(srv.URL+"/base/", "tok", client())
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Upload(t.Context(), "dev", c, audio); err != nil {
		t.Fatalf("Upload = %v", err)
	}
}

func TestUploadOmitsEmptyToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"chunk_id":"`+chunk().ID.String()+`"}`)
	}))
	defer srv.Close()
	u, _ := httpupload.New(srv.URL, "", client())
	if err := u.Upload(t.Context(), "dev", chunk(), audio); err != nil {
		t.Fatal(err)
	}
}

func TestUploadRejectsNonAcks(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"server error": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "down", http.StatusServiceUnavailable) },
		"malformed":    func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{") },
		"wrong chunk":  func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"chunk_id":"other"}`) },
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			u, _ := httpupload.New(srv.URL, "", client())
			if err := u.Upload(t.Context(), "dev", chunk(), audio); !errors.Is(err, httpupload.ErrRejected) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestUploadTransportFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "short")
	}))
	u, _ := httpupload.New(srv.URL, "", client())
	if err := u.Upload(t.Context(), "dev", chunk(), audio); err == nil {
		t.Fatal("truncated body accepted")
	}
	srv.Close()
	if err := u.Upload(t.Context(), "dev", chunk(), audio); err == nil {
		t.Fatal("upload to a closed server succeeded")
	}
	var nilCtx context.Context
	if err := u.Upload(nilCtx, "dev", chunk(), audio); err == nil {
		t.Fatal("nil context accepted")
	}
}

func TestUploadNeverFollowsRedirects(t *testing.T) {
	var followed atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		followed.Store(true)
		_, _ = io.WriteString(w, `{"chunk_id":"`+chunk().ID.String()+`"}`)
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	u, _ := httpupload.New(srv.URL, "tok", client())
	if err := u.Upload(t.Context(), "dev", chunk(), audio); !errors.Is(err, httpupload.ErrRejected) {
		t.Fatalf("err = %v, want ErrRejected", err)
	}
	if followed.Load() {
		t.Fatal("the uploader followed a redirect")
	}
}
