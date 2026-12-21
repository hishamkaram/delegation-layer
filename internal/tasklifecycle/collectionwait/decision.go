package collectionwait

import (
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/interactionview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
)

// Decision preserves supervisor pending evidence when a collection pass ends.
type Decision struct {
	Pending projected.PendingKind
	Waiting bool
}

// Conclude classifies the observations that end this attempt
// before its watch deadline. It never changes publication or native closure.
func Conclude(observed projected.Observation, inspection *taskfacts.TaskInspection, inspectErr error) (Decision, bool) {
	if inspectErr == nil && inspection.Terminal() {
		return Decision{Pending: observed.Pending}, true
	}
	if observed.Pending == projected.PendingLifetimeFinalization {
		return Decision{Pending: observed.Pending, Waiting: true}, true
	}
	// A closure-proven interruption has no runner left to publish; do not wait.
	if observed.Interrupted() {
		return Decision{Pending: observed.Pending}, true
	}
	if interactionview.InteractionWaiting(observed.Interaction) {
		return Decision{Pending: projected.PendingInteraction, Waiting: true}, true
	}
	return Decision{}, false
}
