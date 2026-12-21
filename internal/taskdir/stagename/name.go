package stagename

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const (
	prefix = "stage."
	suffix = ".tmp"
	idSize = 32
)

// Name forms the staging leaf for a generated task-format ID.
func Name(id string) string { return prefix + id + suffix }

// Recognized accepts only canonical stage leaves. A broader prefix can be
// unsafe during root reconciliation even when it is not removable garbage.
func Recognized(name string) bool {
	return len(name) == len(prefix)+idSize+len(suffix) && strings.HasPrefix(name, prefix) && strings.HasSuffix(name, suffix) && recordid.ValidateTaskID(name[len(prefix):len(prefix)+idSize]) == nil
}
