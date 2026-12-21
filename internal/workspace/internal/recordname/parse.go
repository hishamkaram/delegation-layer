package recordname

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// ParseIDName distinguishes an unrelated name from a malformed record in the named family.
func ParseIDName(name, prefix, suffix string) (string, bool, error) {
	if !strings.HasPrefix(name, prefix) {
		return "", false, nil
	}
	if !strings.HasSuffix(name, suffix) {
		return "", true, task.ErrEvidenceFault
	}
	id := strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
	if recordid.ValidateTaskID(id) != nil || prefix+id+suffix != name {
		return "", true, task.ErrEvidenceFault
	}
	return id, true, nil
}
