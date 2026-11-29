package host_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/brian-nunez/earshot/adapter/host"
	"github.com/brian-nunez/earshot/api/chunkid"
)

func TestStartFailures(t *testing.T) {
	e, err := host.New(config(t, t.TempDir(), "", false), newRecorder())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.SetEntropy(strings.NewReader("short"))
	if err := e.Start(); err == nil {
		t.Fatal("Start with exhausted entropy succeeded")
	}
	e.SetEntropy(strings.NewReader(strings.Repeat("x", 10)))
	e.SetClock(time.UnixMilli(1 << 49))
	if err := e.Start(); !errors.Is(err, chunkid.ErrInvalid) {
		t.Fatalf("Start with an out-of-range clock = %v", err)
	}
}
