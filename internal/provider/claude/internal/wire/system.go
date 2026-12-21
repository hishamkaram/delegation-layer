package wire

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// claudeAdvisorySystemControls are the fields a system event of subtype
// selects under the advisory projection, beyond session_id and subtype: the
// init permission authority or the lifecycle controls the interactive closure
// observer reads for that subtype. Any other field, including another
// subtype's control and advisory init metadata, is never selected, so its
// duplicates cannot reject the event.
func claudeAdvisorySystemControls(subtype string) []string {
	switch subtype {
	case "init":
		return []string{"permissionMode"}
	case "session_state_changed":
		return []string{"state"}
	case "task_started":
		return []string{"task_type", "task_id"}
	case "task_notification":
		return []string{"task_id"}
	case "task_updated":
		return []string{"task_id", "patch"}
	default:
		return nil
	}
}

// claudeAdvisorySystemFields selects the subtype first and then only the
// controls of that subtype. A missing or invalid subtype selects nothing
// more; every consumer re-reads the selected subtype and rejects it.
func claudeAdvisorySystemFields(value providerjson.Value) ([]string, error) {
	head, err := value.Object("session_id", "subtype")
	if err != nil {
		return nil, err
	}
	names := []string{"session_id", "subtype"}
	if subtype, present, subtypeErr := streamfield.OptionalString(head, "subtype", 256); subtypeErr == nil && present {
		names = append(names, claudeAdvisorySystemControls(subtype)...)
	}
	return names, nil
}
