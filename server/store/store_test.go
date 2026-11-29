package store

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncate(t *testing.T) {
	short := "short reason"
	if got := truncate(short); got != short {
		t.Fatalf("truncate(%q) = %q", short, got)
	}
	ascii := strings.Repeat("a", maxReasonBytes+10)
	if got := truncate(ascii); len(got) != maxReasonBytes {
		t.Fatalf("ascii length %d", len(got))
	}
	// A three-byte rune straddles the limit and must not be split.
	multi := strings.Repeat("a", maxReasonBytes-1) + "€tail"
	got := truncate(multi)
	if !utf8.ValidString(got) || len(got) != maxReasonBytes-1 {
		t.Fatalf("multi-byte: len %d, valid %v", len(got), utf8.ValidString(got))
	}
}
