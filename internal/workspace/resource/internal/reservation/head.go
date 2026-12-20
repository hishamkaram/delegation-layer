package reservation

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/sequencekey"
)

const prefix = "use-"

func Name(sequence uint64) string        { return sequencekey.Name(prefix, sequence, ".json") }
func ClosureName(sequence uint64) string { return sequencekey.Name(prefix, sequence, "-closed.json") }

// Head selects the most recent sequence, including a closure with no matching reservation.
func Head(names []string) (uint64, bool, bool, error) {
	var latest uint64
	present := false
	active := false
	for _, name := range names {
		suffix := ".json"
		isActive := !strings.HasSuffix(name, "-closed.json")
		if !isActive {
			suffix = "-closed.json"
		}
		sequence, candidate, parseErr := sequencekey.Parse(name, prefix, suffix)
		if parseErr != nil {
			return 0, false, false, parseErr
		}
		if !candidate {
			continue
		}
		if !present || sequence > latest {
			latest = sequence
			present = true
			active = isActive
		} else if sequence == latest {
			active = active || isActive
		}
	}
	return latest, present, active, nil
}
