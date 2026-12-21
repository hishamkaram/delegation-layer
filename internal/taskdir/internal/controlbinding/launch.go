package controlbinding

import (
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

// ReserveLaunch validates a new launch and adds it once to
// the capacity of the set it extends, before it is published.
func (l Identity) ReserveLaunch(facts lifetimefacts.LifetimeLaunchFacts, registrationDigest string, set *launchinventory.Set, startedAt string) (lifetimerecord.LifetimeLaunchRecord, error) {
	candidate := facts.Record(lifetimefacts.Registration{RootID: l.RootID, TaskID: l.OperationID, SHA256: registrationDigest}, startedAt)
	if err := l.ValidateLaunch(candidate, registrationDigest); err != nil {
		return lifetimerecord.LifetimeLaunchRecord{}, err
	}
	if err := set.Reserve(&candidate); err != nil {
		return lifetimerecord.LifetimeLaunchRecord{}, err
	}
	return candidate, nil
}
