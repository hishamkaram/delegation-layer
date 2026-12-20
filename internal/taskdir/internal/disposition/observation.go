package disposition

import (
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// ShouldRead decides whether an administrative disposition may add information.
func ShouldRead(inspection *taskfacts.TaskInspection, lifetime lifetimeclosure.LifetimeEvidence) (bool, error) {
	// Publication and collectible native evidence retain precedence. An
	// unrelated malformed administrative record cannot hide a real outcome.
	closure, closureErr := lifetimeclosure.ResolveLifetimeClosure(lifetime)
	if closureErr != nil {
		return false, closureErr
	}
	return !inspection.Terminal() && !inspection.SealExists && !closure.Closed(), nil
}
