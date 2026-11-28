package httpupload_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/driver/httpupload"
)

// FuzzAck checks that Upload succeeds only when the server returns a 2xx
// ack naming this exact chunk, whatever bytes and status come back.
func FuzzAck(f *testing.F) {
	c := chunk()
	f.Add(200, `{"chunk_id":"`+c.ID.String()+`"}`)
	f.Add(201, `{"chunk_id":"`+c.ID.String()+`","duplicate":true}`)
	f.Add(200, `{"chunk_id":"other"}`)
	f.Add(500, `{"chunk_id":"`+c.ID.String()+`"}`)
	f.Add(200, `{`)
	var mu sync.Mutex
	var status int
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		s, b := status, body
		mu.Unlock()
		w.WriteHeader(s)
		_, _ = io.WriteString(w, b)
	}))
	f.Cleanup(srv.Close)
	u, err := httpupload.New(srv.URL, "", client())
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, s int, b string) {
		if s < 200 || s > 599 {
			return
		}
		mu.Lock()
		status, body = s, b
		mu.Unlock()
		err := u.Upload(t.Context(), "dev", c, audio)
		var ack ingest.Ack
		valid := (s == http.StatusOK || s == http.StatusCreated) &&
			len(b) <= 4<<10 && json.Unmarshal([]byte(b), &ack) == nil && ack.ChunkID == c.ID.String()
		if (err == nil) != valid {
			t.Fatalf("status %d body %q: Upload err = %v, want success %v", s, b, err, valid)
		}
	})
}
