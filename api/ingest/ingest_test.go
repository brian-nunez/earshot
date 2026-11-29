package ingest_test

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/brian-nunez/earshot/api/chunkid"
	"github.com/brian-nunez/earshot/api/ingest"
)

func sample(t *testing.T) ingest.Chunk {
	t.Helper()
	id, err := chunkid.Parse("01HZX3J8Y2B4C6D8E0F2G4H6J8-00000007")
	if err != nil {
		t.Fatal(err)
	}
	return ingest.Chunk{
		ID:          id,
		DeviceID:    "device-1",
		StartedAtMs: 1_700_000_000_000,
		DurationMs:  30_000,
		SHA256:      sha256.Sum256([]byte("audio")),
		Codec:       ingest.CodecWAV,
	}
}

func TestHeadersRoundTrip(t *testing.T) {
	for _, codec := range []ingest.Codec{ingest.CodecWAV, ingest.CodecOpus} {
		c := sample(t)
		c.Codec = codec
		h := http.Header{}
		c.WriteHeaders(h)
		if h.Get("Content-Type") != codec.ContentType() {
			t.Fatalf("Content-Type = %q", h.Get("Content-Type"))
		}
		got, err := ingest.Parse(c.Path(), h)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if got != c {
			t.Fatalf("round trip = %+v, want %+v", got, c)
		}
	}
}

func TestValidDeviceID(t *testing.T) {
	for _, id := range []string{"a", "device-1", "A.b_C-9", strings.Repeat("x", 128)} {
		if !ingest.ValidDeviceID(id) {
			t.Errorf("ValidDeviceID(%q) = false", id)
		}
	}
	for _, id := range []string{"", ".", "..", "a b", "a/b", "é", strings.Repeat("x", 129)} {
		if ingest.ValidDeviceID(id) {
			t.Errorf("ValidDeviceID(%q) = true", id)
		}
	}
}

func TestContractConstants(t *testing.T) {
	c := sample(t)
	if c.Path() != "/v1/chunks/01HZX3J8Y2B4C6D8E0F2G4H6J8-00000007" {
		t.Fatalf("Path() = %q", c.Path())
	}
	if ingest.CodecOpus.ContentType() != "audio/ogg; codecs=opus" || ingest.CodecWAV.ContentType() != "audio/wav" {
		t.Fatal("content types changed")
	}
}

func TestParseRejectsInvalid(t *testing.T) {
	cases := map[string]func(path *string, h http.Header){
		"wrong path prefix": func(p *string, _ http.Header) { *p = "/v2/chunks/x" },
		"bad chunk id":      func(p *string, _ http.Header) { *p = ingest.PathChunks + "nope" },
		"missing device":    func(_ *string, h http.Header) { h.Del(ingest.HeaderDeviceID) },
		"long device":       func(_ *string, h http.Header) { h.Set(ingest.HeaderDeviceID, strings.Repeat("d", 129)) },
		"dot device":        func(_ *string, h http.Header) { h.Set(ingest.HeaderDeviceID, "..") },
		"slash device":      func(_ *string, h http.Header) { h.Set(ingest.HeaderDeviceID, "a/b") },
		"negative start":    func(_ *string, h http.Header) { h.Set(ingest.HeaderStartedAt, "-1") },
		"padded start":      func(_ *string, h http.Header) { h.Set(ingest.HeaderStartedAt, "01") },
		"huge start":        func(_ *string, h http.Header) { h.Set(ingest.HeaderStartedAt, "281474976710656") },
		"long duration":     func(_ *string, h http.Header) { h.Set(ingest.HeaderDuration, "300001") },
		"text duration":     func(_ *string, h http.Header) { h.Set(ingest.HeaderDuration, "abc") },
		"unknown codec":     func(_ *string, h http.Header) { h.Set(ingest.HeaderCodec, "mp3") },
		"short sha":         func(_ *string, h http.Header) { h.Set(ingest.HeaderSHA256, "abcd") },
		"upper sha":         func(_ *string, h http.Header) { h.Set(ingest.HeaderSHA256, strings.Repeat("A", 64)) },
		"non-hex sha":       func(_ *string, h http.Header) { h.Set(ingest.HeaderSHA256, strings.Repeat("z", 64)) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := sample(t)
			h := http.Header{}
			c.WriteHeaders(h)
			path := c.Path()
			mutate(&path, h)
			if _, err := ingest.Parse(path, h); !errors.Is(err, ingest.ErrInvalidChunk) {
				t.Fatalf("Parse err = %v, want ErrInvalidChunk", err)
			}
		})
	}
}

// FuzzParse checks that accepted metadata survives a header round trip, so
// a chunk the server accepts is one a device can describe exactly.
func FuzzParse(f *testing.F) {
	f.Add("/v1/chunks/01HZX3J8Y2B4C6D8E0F2G4H6J8-00000007", "device-1", "1700000000000", "30000",
		"2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae", "wav")
	f.Add("/v1/chunks/x", "", "-1", "1e3", "", "opus")
	f.Fuzz(func(t *testing.T, path, device, started, duration, sum, codec string) {
		h := http.Header{}
		h.Set(ingest.HeaderDeviceID, device)
		h.Set(ingest.HeaderStartedAt, started)
		h.Set(ingest.HeaderDuration, duration)
		h.Set(ingest.HeaderSHA256, sum)
		h.Set(ingest.HeaderCodec, codec)
		c, err := ingest.Parse(path, h)
		if err != nil {
			return
		}
		out := http.Header{}
		c.WriteHeaders(out)
		again, err := ingest.Parse(c.Path(), out)
		if err != nil || again != c {
			t.Fatalf("round trip of %+v = %+v, %v", c, again, err)
		}
	})
}

func TestFieldBoundaries(t *testing.T) {
	if !ingest.ValidDeviceID("azAZ09") {
		t.Fatal("alphabet edges rejected")
	}
	for _, id := range []string{"`", "{", "@", "[", "/", ":"} {
		if ingest.ValidDeviceID(id) {
			t.Errorf("ValidDeviceID(%q) = true", id)
		}
	}
	c := sample(t)
	c.StartedAtMs, c.DurationMs = 0, ingest.MaxDurationMs
	h := http.Header{}
	c.WriteHeaders(h)
	if got, err := ingest.Parse(c.Path(), h); err != nil || got != c {
		t.Fatalf("limits rejected: %v", err)
	}
	c.StartedAtMs = 1<<48 - 1
	c.WriteHeaders(h)
	if _, err := ingest.Parse(c.Path(), h); err != nil {
		t.Fatalf("largest start rejected: %v", err)
	}
}
