package stop

import (
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func releaseLifetimeOwnerAfterPending(pending <-chan struct{}, owner guardiansetup.Owner) error {
	if owner == nil {
		return task.ErrEvidenceFault
	}
	if pending != nil {
		// The pending supervisor mutation can still stop the managed guardian.
		// Releasing its lifetime lease first would let a new guardian launch
		// while that older mutation remains capable of ending the queue row.
		<-pending
	}
	return owner.Release()
}
