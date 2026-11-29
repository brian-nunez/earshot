package ingest

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Sentinel errors. Match them with errors.Is.
var (
	// ErrUnauthorized reports a request without valid credentials.
	ErrUnauthorized = errors.New("ingest: unauthorized")
	// ErrInvalidConfig reports a Handler or Authenticator built from
	// unusable settings.
	ErrInvalidConfig = errors.New("ingest: invalid config")
)

// Authenticator decides whether a request may upload chunks.
type Authenticator interface {
	// Authenticate returns nil to admit r, or an error matching
	// ErrUnauthorized to reject it. Any other error answers 500.
	Authenticate(r *http.Request) error
}

// StaticTokens admits requests that carry one of a fixed set of bearer
// tokens in the Authorization header. Create one with NewStaticTokens.
type StaticTokens struct {
	sums [][sha256.Size]byte
}

// NewStaticTokens returns an Authenticator that accepts tokens. It fails
// with ErrInvalidConfig when tokens is empty or holds an empty token.
func NewStaticTokens(tokens ...string) (*StaticTokens, error) {
	if len(tokens) == 0 {
		return nil, fmt.Errorf("%w: no auth tokens", ErrInvalidConfig)
	}
	a := &StaticTokens{sums: make([][sha256.Size]byte, len(tokens))}
	for i, t := range tokens {
		if t == "" {
			return nil, fmt.Errorf("%w: empty auth token", ErrInvalidConfig)
		}
		a.sums[i] = sha256.Sum256([]byte(t))
	}
	return a, nil
}

// Authenticate admits r when its Authorization header is "Bearer <token>"
// for a configured token. It compares hashes of every configured token in
// constant time, so timing reveals neither the token nor which one matched.
func (a *StaticTokens) Authenticate(r *http.Request) error {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return fmt.Errorf("%w: missing bearer token", ErrUnauthorized)
	}
	sum := sha256.Sum256([]byte(token))
	match := 0
	for i := range a.sums {
		match |= subtle.ConstantTimeCompare(sum[:], a.sums[i][:])
	}
	if match != 1 {
		return fmt.Errorf("%w: unknown token", ErrUnauthorized)
	}
	return nil
}
