package chunkid

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// ErrInvalid reports a malformed session or chunk ID.
var ErrInvalid = errors.New("chunkid: invalid id")

// crockford is the Crockford base32 alphabet used by ULIDs.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

const (
	// sessionLen is the length of an encoded session ID.
	sessionLen = 26
	// seqLen is the fixed width of the decimal sequence number.
	seqLen = 8
	// MaxSeq is the largest sequence number an ID can carry.
	MaxSeq = 99_999_999
	// maxMillis is the largest timestamp a session ID can carry (48 bits).
	maxMillis = 1<<48 - 1
)

// SessionID identifies one recording session. It is a ULID: a 48-bit Unix
// millisecond timestamp followed by 80 random bits, in Crockford base32, so
// session IDs sort by start time.
type SessionID string

// NewSessionID encodes startedAtMs and entropy as a session ID. It fails when
// startedAtMs is negative or does not fit in 48 bits.
func NewSessionID(startedAtMs int64, entropy [10]byte) (SessionID, error) {
	if startedAtMs < 0 || startedAtMs > maxMillis {
		return "", fmt.Errorf("%w: timestamp %d out of range", ErrInvalid, startedAtMs)
	}
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(startedAtMs))
	var raw [16]byte
	copy(raw[:6], ts[2:])
	copy(raw[6:], entropy[:])
	return SessionID(encode(raw)), nil
}

// ParseSessionID validates s as a canonical session ID.
func ParseSessionID(s string) (SessionID, error) {
	if len(s) != sessionLen {
		return "", fmt.Errorf("%w: session id length %d", ErrInvalid, len(s))
	}
	// The first character carries only 3 bits of a 128-bit value.
	if s[0] > '7' {
		return "", fmt.Errorf("%w: session id overflows 128 bits", ErrInvalid)
	}
	for i := range len(s) {
		if strings.IndexByte(crockford, s[i]) < 0 {
			return "", fmt.Errorf("%w: session id character %q", ErrInvalid, s[i])
		}
	}
	return SessionID(s), nil
}

// StartedAtMs returns the Unix millisecond timestamp encoded in a valid id.
func (id SessionID) StartedAtMs() int64 {
	var ms int64
	// The first 10 characters carry 50 bits; the top 2 are always zero.
	for i := range 10 {
		ms = ms<<5 | int64(strings.IndexByte(crockford, id[i]))
	}
	return ms
}

// encode renders 128 bits as 26 Crockford base32 characters.
func encode(raw [16]byte) string {
	var out [sessionLen]byte
	// Treat raw as a 128-bit big-endian number padded to 130 bits.
	hi := uint64(raw[0])<<56 | uint64(raw[1])<<48 | uint64(raw[2])<<40 | uint64(raw[3])<<32 |
		uint64(raw[4])<<24 | uint64(raw[5])<<16 | uint64(raw[6])<<8 | uint64(raw[7])
	lo := uint64(raw[8])<<56 | uint64(raw[9])<<48 | uint64(raw[10])<<40 | uint64(raw[11])<<32 |
		uint64(raw[12])<<24 | uint64(raw[13])<<16 | uint64(raw[14])<<8 | uint64(raw[15])
	for i := sessionLen - 1; i >= 0; i-- {
		out[i] = crockford[lo&31]
		lo = lo>>5 | hi<<59
		hi >>= 5
	}
	return string(out[:])
}

// ID identifies one chunk: its session and its zero-based position in it.
type ID struct {
	Session SessionID
	Seq     int
}

// New returns the ID of chunk seq in session. It fails when seq is outside
// [0, MaxSeq].
func New(session SessionID, seq int) (ID, error) {
	if seq < 0 || seq > MaxSeq {
		return ID{}, fmt.Errorf("%w: sequence %d out of range", ErrInvalid, seq)
	}
	return ID{Session: session, Seq: seq}, nil
}

// String renders the ID as <session>-<seq>, with seq zero-padded to 8
// digits so IDs sort by session start and then by position.
func (id ID) String() string {
	return fmt.Sprintf("%s-%0*d", id.Session, seqLen, id.Seq)
}

// Parse validates s as a canonical chunk ID.
func Parse(s string) (ID, error) {
	session, seq, ok := strings.Cut(s, "-")
	if !ok || len(seq) != seqLen {
		return ID{}, fmt.Errorf("%w: chunk id %q", ErrInvalid, s)
	}
	sid, err := ParseSessionID(session)
	if err != nil {
		return ID{}, err
	}
	n := 0
	for i := range len(seq) {
		if seq[i] < '0' || seq[i] > '9' {
			return ID{}, fmt.Errorf("%w: chunk sequence %q", ErrInvalid, seq)
		}
		n = n*10 + int(seq[i]-'0')
	}
	return ID{Session: sid, Seq: n}, nil
}
