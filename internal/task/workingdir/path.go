package workingdir

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
)

// IsCanonicalCwd reports whether value has the lexical shape saved as a task
// working directory: nonblank, free of NUL bytes, absolute, and already clean.
// It does not consult the filesystem, resolve links, or require UTF-8.
func IsCanonicalCwd(value string) bool {
	return recordtext.Nonblank(value) && filepath.IsAbs(value) && filepath.Clean(value) == value
}
