package migrationfault

import (
	"fmt"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Group classifies a failed step of an inspection group
// migration, always with its cause, as follows: state
// that cannot be read or changed as required needs migration, while a
// failure to prove a record durable says nothing about that state and is
// returned as the storage fault it is, so a retry repeats the proof.
func Group(cause error, format string, args ...any) error {
	return Classify(grouprecord.ErrGroupMigrationRequired, cause, format, args...)
}

// Classify classifies a failed step under sentinel, the migration state
// the step's failure means, through the shared classification owner.
func Classify(sentinel, cause error, format string, args ...any) error {
	return prooferr.Classify(sentinel, fmt.Errorf(format+": %w", append(args, cause)...))
}
