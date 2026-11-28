package host

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/brian-nunez/earshot/api/ingest"
)

// FuzzParseConfig checks that any configuration the bridge sends is either
// rejected or fully valid, and that an accepted one round-trips exactly.
func FuzzParseConfig(f *testing.F) {
	f.Add(`{"data_dir":"/data","device_id":"dev-1","server_url":"","auth_token":"","sample_rate":16000,"channels":1,"sharing":true}`)
	f.Add(`{"data_dir":"rel","device_id":"a/b"}`)
	f.Add(`{"data_dir":"/d","extra":1}`)
	f.Add(`[]`)
	f.Fuzz(func(t *testing.T, raw string) {
		c, err := parseConfig(raw)
		if err != nil {
			return
		}
		if !filepath.IsAbs(c.DataDir) || !ingest.ValidDeviceID(c.DeviceID) {
			t.Fatalf("accepted invalid config %+v", c)
		}
		again, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		back, err := parseConfig(string(again))
		if err != nil || back != c {
			t.Fatalf("round trip of %+v = %+v, %v", c, back, err)
		}
	})
}
