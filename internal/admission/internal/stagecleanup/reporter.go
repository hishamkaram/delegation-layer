package stagecleanup

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// errNoStageCleanupReporter refuses an admission wired without a diagnostic
// sink for stage cleanup failures, which would otherwise be dropped.
var errNoStageCleanupReporter = fmt.Errorf("%w: inspection admission has no stage cleanup reporter", task.ErrInvariantFault)

// RequireReporter refuses work that could silently lose a cleanup failure.
func RequireReporter(report func(error)) error {
	if report == nil {
		return errNoStageCleanupReporter
	}
	return nil
}

// MissingReporter identifies the refusal independently of other invariant faults.
func MissingReporter(err error) bool { return errors.Is(err, errNoStageCleanupReporter) }
