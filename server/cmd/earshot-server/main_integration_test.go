//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/brian-nunez/bkit/objex/drivers/s3"

	"github.com/brian-nunez/earshot/api/chunkid"
	wire "github.com/brian-nunez/earshot/api/ingest"
)

// TestServerEndToEnd boots the real server binary's run function against
// Postgres and an S3-compatible bucket, uploads a chunk twice, and checks
// the ack, the duplicate ack, and the stored object.
func TestServerEndToEnd(t *testing.T) {
	env := map[string]string{
		"DATABASE_URL":                 requireEnv(t, "EARSHOT_TEST_DATABASE_URL"),
		"EARSHOT_S3_ENDPOINT":          requireEnv(t, "EARSHOT_TEST_S3_ENDPOINT"),
		"EARSHOT_S3_ACCESS_KEY_ID":     requireEnv(t, "EARSHOT_TEST_S3_ACCESS_KEY_ID"),
		"EARSHOT_S3_SECRET_ACCESS_KEY": requireEnv(t, "EARSHOT_TEST_S3_SECRET_ACCESS_KEY"),
		"EARSHOT_S3_REGION":            "us-east-1",
		"EARSHOT_S3_PATH_STYLE":        "true",
		"EARSHOT_BUCKET":               "earshot-e2e-" + strconv.FormatInt(time.Now().UnixNano(), 36),
		"EARSHOT_AUTH_TOKENS":          "e2e-token",
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client, err := s3.New(ctx, s3.WithEndpoint(env["EARSHOT_S3_ENDPOINT"]), s3.WithRegion("us-east-1"), s3.WithPathStyle(),
		s3.WithCredentials(env["EARSHOT_S3_ACCESS_KEY_ID"], env["EARSHOT_S3_SECRET_ACCESS_KEY"], ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CreateBucket(ctx, env["EARSHOT_BUCKET"]); err != nil {
		t.Fatal(err)
	}

	addr := freeAddr(t)
	env["EARSHOT_LISTEN"] = addr
	done := make(chan error, 1)
	go func() { done <- run(ctx, nil, func(k string) string { return env[k] }, io.Discard) }()
	base := "http://" + addr
	waitHealthy(t, base, done)

	audio := []byte("RIFF....WAVEfmt end-to-end")
	meta := wire.Chunk{
		ID:          chunkid.ID{Session: "01HZX3J8Y2B4C6D8E0F2G4H6J8", Seq: 0},
		DeviceID:    "e2e-device",
		StartedAtMs: 1_700_000_000_000,
		DurationMs:  30_000,
		SHA256:      sha256.Sum256(audio),
		Codec:       wire.CodecWAV,
	}
	for i, wantDuplicate := range []bool{false, true} {
		ack := put(t, base, meta, audio)
		if ack.ChunkID != meta.ID.String() || ack.Duplicate != wantDuplicate {
			t.Fatalf("upload %d ack = %+v, want duplicate %v", i, ack, wantDuplicate)
		}
	}
	var keys int
	for info, err := range client.Bucket(env["EARSHOT_BUCKET"]).List(ctx) {
		if err != nil {
			t.Fatal(err)
		}
		if info.Size != int64(len(audio)) {
			t.Fatalf("object %s has %d bytes", info.Key, info.Size)
		}
		keys++
	}
	if keys != 1 {
		t.Fatalf("bucket holds %d objects, want 1", keys)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v after shutdown", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("server did not shut down")
	}
}

func requireEnv(t *testing.T, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Fatalf("%s is not set; run make test-integration", name)
	}
	return v
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func waitHealthy(t *testing.T, base string, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("server exited during startup: %v", err)
		default:
		}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/healthz", nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusNoContent {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("server never became healthy")
}

func put(t *testing.T, base string, meta wire.Chunk, audio []byte) wire.Ack {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, base+meta.Path(), bytes.NewReader(audio))
	if err != nil {
		t.Fatal(err)
	}
	meta.WriteHeaders(req.Header)
	req.Header.Set("Authorization", "Bearer e2e-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT %s = %d %s", meta.Path(), resp.StatusCode, body)
	}
	var ack wire.Ack
	if err := json.Unmarshal(body, &ack); err != nil {
		t.Fatal(err)
	}
	return ack
}
