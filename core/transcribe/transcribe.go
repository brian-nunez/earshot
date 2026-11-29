package transcribe

import (
	"cmp"
	"slices"

	"github.com/brian-nunez/earshot/core/domain"
)

// Plan returns the engines that should transcribe a new chunk on the
// device, best first.
//
// With sharing on, the server transcribes, so Plan returns nothing. With
// sharing off, Plan returns the single best device engine: the one with the
// lowest priority, ties broken by ID. Server engines are never planned on
// the device. Further engines can re-transcribe the chunk later; each one
// adds a transcript instead of replacing one.
func Plan(engines []domain.Engine, sharing bool) []domain.EngineID {
	if sharing {
		return nil
	}
	var device []domain.Engine
	for _, e := range engines {
		if e.Location == domain.LocationDevice {
			device = append(device, e)
		}
	}
	if len(device) == 0 {
		return nil
	}
	best := slices.MinFunc(device, Compare)
	return []domain.EngineID{best.ID}
}

// Compare orders engines by preference: lower priority first, then by ID.
func Compare(a, b domain.Engine) int {
	return cmp.Or(cmp.Compare(a.Priority, b.Priority), cmp.Compare(a.ID, b.ID))
}
