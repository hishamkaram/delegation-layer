package upgradediagnostic

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
)

// PredecessorSubject is internal observation metadata. Pair paths
// are the retained selection, never a new executable lookup or public output.
type PredecessorSubject struct {
	Observation      upgradestate.PrivateUpgradeObservation `json:"-"`
	Diagnostic       Diagnostic                             `json:"-"`
	ClientExecutable string                                 `json:"-"`
	DaemonExecutable string                                 `json:"-"`
}

// Equal compares values rather than the addresses of optional receipt snapshots.
func (subject PredecessorSubject) Equal(other PredecessorSubject) bool {
	left, right := subject.Diagnostic, other.Diagnostic
	if (left.PredecessorShutdown == nil) != (right.PredecessorShutdown == nil) {
		return false
	}
	if left.PredecessorShutdown != nil && *left.PredecessorShutdown != *right.PredecessorShutdown {
		return false
	}
	left.PredecessorShutdown, right.PredecessorShutdown = nil, nil
	return subject.Observation == other.Observation && subject.ClientExecutable == other.ClientExecutable && subject.DaemonExecutable == other.DaemonExecutable && left == right
}
