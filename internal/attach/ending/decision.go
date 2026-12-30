// Package ending decides whether a watcher may say that a task has ended.
package ending

import "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"

// Decision is what the saved records allow a watcher to do now.
type Decision int

const (
	// Watch means that more may come.
	Watch Decision = iota
	// Published means that a final result exists and cannot change.
	Published
	// NeverStarted means that a stop came before the launch, for good.
	NeverStarted
	// Closed means that the provider is proven gone without a result. Its
	// runner may still be saving one until it lets go of the task.
	Closed
	// Uncollected means that the output is sealed and no result was published.
	// The runner normally publishes it next, until it lets go of the task.
	Uncollected
	// Unproven means that the records do not say what happened.
	Unproven
)

// Decide reads one observation. A published result outweighs everything else.
func Decide(observed activity.Observation) Decision {
	inspection := observed.Evidence.Inspection
	switch {
	case inspection != nil && inspection.Outcome != nil:
		return Published
	case observed.State.Name == activity.Unknown:
		// A queue that did not confirm the task yet may still start it.
		if observed.State.Reason == activity.QueueUnconfirmed {
			return Watch
		}
		return Unproven
	case observed.State.Reason == activity.CancelledBeforeLaunch:
		return NeverStarted
	case inspection != nil && inspection.SealExists:
		return Uncollected
	case observed.State.Name == activity.Ended:
		return Closed
	}
	return Watch
}

// NeedsRelease reports a decision that a runner which still holds the task can
// overturn.
func (d Decision) NeedsRelease() bool { return d == Closed || d == Uncollected }
