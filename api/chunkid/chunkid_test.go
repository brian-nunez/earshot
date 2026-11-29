package chunkid_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/brian-nunez/earshot/api/chunkid"
)

func TestNewSessionIDEncodesTimeAndSorts(t *testing.T) {
	a, err := chunkid.NewSessionID(1_700_000_000_000, [10]byte{0xff})
	if err != nil {
		t.Fatal(err)
	}
	b, err := chunkid.NewSessionID(1_700_000_000_001, [10]byte{})
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 26 || a >= b {
		t.Fatalf("ids %q, %q: want 26 chars, sorted by time", a, b)
	}
	if got := a.StartedAtMs(); got != 1_700_000_000_000 {
		t.Fatalf("StartedAtMs = %d", got)
	}
}

func TestNewSessionIDKnownVector(t *testing.T) {
	// Max timestamp with all-ones entropy is the largest ULID.
	var ones [10]byte
	for i := range ones {
		ones[i] = 0xff
	}
	id, err := chunkid.NewSessionID(1<<48-1, ones)
	if err != nil {
		t.Fatal(err)
	}
	if id != "7ZZZZZZZZZZZZZZZZZZZZZZZZZ" {
		t.Fatalf("max ulid = %q", id)
	}
	zero, err := chunkid.NewSessionID(0, [10]byte{})
	if err != nil {
		t.Fatal(err)
	}
	if zero != chunkid.SessionID(strings.Repeat("0", 26)) {
		t.Fatalf("zero ulid = %q", zero)
	}
}

func TestNewSessionIDRejectsOutOfRange(t *testing.T) {
	for _, ms := range []int64{-1, 1 << 48} {
		if _, err := chunkid.NewSessionID(ms, [10]byte{}); !errors.Is(err, chunkid.ErrInvalid) {
			t.Errorf("NewSessionID(%d) err = %v, want ErrInvalid", ms, err)
		}
	}
}

func TestParseSessionID(t *testing.T) {
	valid := "01HZX3J8Y2B4C6D8E0F2G4H6J8"
	if _, err := chunkid.ParseSessionID(valid); err != nil {
		t.Fatalf("ParseSessionID(%q): %v", valid, err)
	}
	for _, bad := range []string{"", "01HZX", "81HZX3J8Y2B4C6D8E0F2G4H6J8", "01HZX3J8Y2B4C6D8E0F2G4H6JI", "01hzx3j8y2b4c6d8e0f2g4h6j8"} {
		if _, err := chunkid.ParseSessionID(bad); !errors.Is(err, chunkid.ErrInvalid) {
			t.Errorf("ParseSessionID(%q) err = %v, want ErrInvalid", bad, err)
		}
	}
}

func TestChunkIDRoundTrip(t *testing.T) {
	sid, err := chunkid.NewSessionID(1_700_000_000_000, [10]byte{7})
	if err != nil {
		t.Fatal(err)
	}
	id, err := chunkid.New(sid, 42)
	if err != nil {
		t.Fatal(err)
	}
	s := id.String()
	if !strings.HasSuffix(s, "-00000042") {
		t.Fatalf("String() = %q", s)
	}
	got, err := chunkid.Parse(s)
	if err != nil || got != id {
		t.Fatalf("Parse(%q) = %v, %v; want %v", s, got, err, id)
	}
}

func TestNewRejectsSequenceOutOfRange(t *testing.T) {
	for _, seq := range []int{-1, chunkid.MaxSeq + 1} {
		if _, err := chunkid.New("01HZX3J8Y2B4C6D8E0F2G4H6J8", seq); !errors.Is(err, chunkid.ErrInvalid) {
			t.Errorf("New(seq=%d) err = %v, want ErrInvalid", seq, err)
		}
	}
}

func TestParseRejectsMalformed(t *testing.T) {
	sid := "01HZX3J8Y2B4C6D8E0F2G4H6J8"
	for _, bad := range []string{
		"", sid, sid + "-1", sid + "-0000000a", sid + "-+0000001", "bad-00000001", sid + "-000000001",
	} {
		if _, err := chunkid.Parse(bad); !errors.Is(err, chunkid.ErrInvalid) {
			t.Errorf("Parse(%q) err = %v, want ErrInvalid", bad, err)
		}
	}
}

// FuzzParse checks that every accepted chunk ID renders back to itself, so
// devices and the server agree on one canonical form.
func FuzzParse(f *testing.F) {
	f.Add("01HZX3J8Y2B4C6D8E0F2G4H6J8-00000042")
	f.Add("7ZZZZZZZZZZZZZZZZZZZZZZZZZ-99999999")
	f.Add("00000000000000000000000000-00000000")
	f.Add("01HZX3J8Y2B4C6D8E0F2G4H6J8--0000001")
	f.Fuzz(func(t *testing.T, s string) {
		id, err := chunkid.Parse(s)
		if err != nil {
			return
		}
		if id.String() != s {
			t.Fatalf("Parse(%q).String() = %q", s, id.String())
		}
	})
}

// FuzzSessionID checks the ULID encoding round-trips its timestamp.
func FuzzSessionID(f *testing.F) {
	f.Add(int64(0), []byte{})
	f.Add(int64(1<<48-1), []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, ms int64, raw []byte) {
		var entropy [10]byte
		copy(entropy[:], raw)
		id, err := chunkid.NewSessionID(ms, entropy)
		if err != nil {
			return
		}
		if _, err := chunkid.ParseSessionID(string(id)); err != nil {
			t.Fatalf("ParseSessionID(%q): %v", id, err)
		}
		if id.StartedAtMs() != ms {
			t.Fatalf("StartedAtMs = %d, want %d", id.StartedAtMs(), ms)
		}
	})
}

func TestSequenceBoundaries(t *testing.T) {
	sid := chunkid.SessionID("01HZX3J8Y2B4C6D8E0F2G4H6J8")
	for _, seq := range []int{0, chunkid.MaxSeq} {
		id, err := chunkid.New(sid, seq)
		if err != nil {
			t.Fatalf("New(seq=%d): %v", seq, err)
		}
		got, err := chunkid.Parse(id.String())
		if err != nil || got.Seq != seq {
			t.Fatalf("Parse(%q) = %v, %v", id, got, err)
		}
	}
	for _, s := range []string{"-0000000/", "-0000000:"} {
		if _, err := chunkid.Parse(string(sid) + s); !errors.Is(err, chunkid.ErrInvalid) {
			t.Errorf("Parse(%q) accepted a non-digit next to '0'..'9'", s)
		}
	}
}
