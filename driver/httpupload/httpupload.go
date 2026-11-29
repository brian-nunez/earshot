package httpupload

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/brian-nunez/earshot/api/ingest"
	"github.com/brian-nunez/earshot/core/domain"
)

// Errors returned by Upload and New.
var (
	// ErrRejected reports a response other than an ack for the chunk.
	ErrRejected = errors.New("httpupload: server rejected chunk")
	// ErrConfig reports an invalid server URL or client.
	ErrConfig = errors.New("httpupload: invalid configuration")
)

// maxAckBytes bounds the ack response body.
const maxAckBytes = 4 << 10

// Uploader PUTs chunks to the earshot server. It implements port.Uploader.
type Uploader struct {
	base   *url.URL
	token  string
	client *http.Client
}

// New returns an Uploader for the server at baseURL. The URL must be https,
// or http to a loopback or emulator host for development. token is sent as
// a bearer token. client must set a timeout.
func New(baseURL, token string, client *http.Client) (*Uploader, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrConfig, err)
	}
	if u.Host == "" || (u.Scheme != "https" && (u.Scheme != "http" || !devHost(u.Hostname()))) {
		return nil, fmt.Errorf("%w: server url must be https: %q", ErrConfig, baseURL)
	}
	if client == nil || client.Timeout <= 0 {
		return nil, fmt.Errorf("%w: client needs a timeout", ErrConfig)
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	// Never follow redirects: a redirect would resend the chunk and its
	// bearer token to another URL, possibly over plain http. A redirect is
	// treated as a rejection, and the chunk stays queued.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Uploader{base: u, token: token, client: &c}, nil
}

// devHost reports hosts allowed over plain http: loopback and the Android
// emulator's alias for the host machine.
func devHost(h string) bool {
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || h == "10.0.2.2"
}

// Upload implements port.Uploader. It returns nil only when the server acks
// this chunk.
func (u *Uploader) Upload(ctx context.Context, deviceID string, c domain.Chunk, audio []byte) error {
	meta := ingest.Chunk{
		ID:          c.ID,
		DeviceID:    deviceID,
		StartedAtMs: c.StartedAtMs,
		DurationMs:  c.DurationMs,
		SHA256:      c.SHA256,
		Codec:       c.Codec,
	}
	target := *u.base
	target.Path += meta.Path()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target.String(), bytes.NewReader(audio))
	if err != nil {
		return err
	}
	meta.WriteHeaders(req.Header)
	if u.token != "" {
		req.Header.Set("Authorization", "Bearer "+u.token)
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAckBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("%w: %s: %s", ErrRejected, resp.Status, strings.TrimSpace(string(body)))
	}
	var ack ingest.Ack
	if err := json.Unmarshal(body, &ack); err != nil {
		return fmt.Errorf("%w: malformed ack: %w", ErrRejected, err)
	}
	if ack.ChunkID != c.ID.String() {
		return fmt.Errorf("%w: ack for %q, want %q", ErrRejected, ack.ChunkID, c.ID)
	}
	return nil
}
