package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/brian-nunez/earshot/core/domain"
)

// wireFixture reads a shared contract fixture from contract/wire.
func wireFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "contract", "wire", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// sameJSON compares two JSON documents by value.
func sameJSON(t *testing.T, got, want []byte) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("JSON differs from the contract fixture:\n got %s\nwant %s", got, want)
	}
}

// TestConfigContract decodes the bridges' config fixture with unknown
// fields rejected, and encodes it back to the same document.
func TestConfigContract(t *testing.T) {
	raw := wireFixture(t, "config.json")
	c, err := parseConfig(string(raw))
	if err != nil {
		t.Fatalf("Go rejects the bridges' config: %v", err)
	}
	out, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, out, raw)
}

// TestEventContract encodes one event of every kind exactly as the bridges
// expect to decode it.
func TestEventContract(t *testing.T) {
	events := []domain.Event{
		{Kind: domain.EventChunkSaved, ChunkID: "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000000", AtMs: 1700000000000},
		{Kind: domain.EventChunkUploaded, ChunkID: "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000000", AtMs: 1700000001000},
		{Kind: domain.EventChunkDeleted, ChunkID: "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000000", AtMs: 1700000002000},
		{Kind: domain.EventTranscriptSaved, ChunkID: "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000000", Message: "device.apple.speech", AtMs: 1700000003000},
		{Kind: domain.EventError, Message: "upload failed", AtMs: 1700000004000},
	}
	var got []json.RawMessage
	sink := hostEvents{host: hostFunc(func(s string) { got = append(got, json.RawMessage(s)) })}
	for _, e := range events {
		sink.Emit(e)
	}
	out, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, out, wireFixture(t, "events.json"))
}

// TestSearchHitContract encodes search hits exactly as the bridges expect.
func TestSearchHitContract(t *testing.T) {
	hits := []hit{
		{ChunkID: "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000000", StartedAtMs: 1700000000000, StartMs: 0, EndMs: 800, Text: "meet at the cafe"},
		{ChunkID: "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000001", StartedAtMs: 1700000030000, StartMs: 1200, EndMs: 2400, Text: "at noon"},
	}
	out, err := json.Marshal(hits)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, out, wireFixture(t, "search_hits.json"))
}

// hostFunc adapts a function to Host.
type hostFunc func(string)

// OnEvent implements Host.
func (f hostFunc) OnEvent(eventJSON string) { f(eventJSON) }
