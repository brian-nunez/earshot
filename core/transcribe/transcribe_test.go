package transcribe_test

import (
	"slices"
	"testing"

	"github.com/brian-nunez/earshot/core/domain"
	"github.com/brian-nunez/earshot/core/transcribe"
)

var (
	whisper  = domain.Engine{ID: "device.whisper", Location: domain.LocationDevice, Priority: domain.PriorityDeviceWhisper}
	platform = domain.Engine{ID: "device.apple.speech", Location: domain.LocationDevice, Priority: domain.PriorityDevicePlatform}
	server   = domain.Engine{ID: "server.whisper", Location: domain.LocationServer, Priority: domain.PriorityServer}
)

func TestPlan(t *testing.T) {
	cases := []struct {
		name    string
		engines []domain.Engine
		sharing bool
		want    []domain.EngineID
	}{
		{"sharing on leaves transcription to the server", []domain.Engine{whisper, platform}, true, nil},
		{"no engines", nil, false, nil},
		{"server engines never run on device", []domain.Engine{server}, false, nil},
		{"device whisper beats platform", []domain.Engine{platform, server, whisper}, false, []domain.EngineID{"device.whisper"}},
		{"platform when no whisper", []domain.Engine{server, platform}, false, []domain.EngineID{"device.apple.speech"}},
	}
	for _, c := range cases {
		if got := transcribe.Plan(c.engines, c.sharing); !slices.Equal(got, c.want) {
			t.Errorf("%s: Plan = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCompareBreaksTiesByID(t *testing.T) {
	a := domain.Engine{ID: "a", Priority: 200}
	b := domain.Engine{ID: "b", Priority: 200}
	if transcribe.Compare(a, b) >= 0 || transcribe.Compare(b, a) <= 0 || transcribe.Compare(a, a) != 0 {
		t.Fatal("Compare does not order equal priorities by ID")
	}
	engines := []domain.Engine{server, platform, whisper}
	slices.SortFunc(engines, transcribe.Compare)
	if engines[0] != whisper || engines[1] != platform || engines[2] != server {
		t.Fatalf("sorted = %v", engines)
	}
}
