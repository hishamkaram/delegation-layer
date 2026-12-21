package ownership

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// Snapshot is a point-in-time, identity-bound process observation.
// Cooperative process-group scopes use it to retain descendants across nested
// sessions and process groups created by provider tools. Linux exact cgroups do
// not need this fallback.
type Snapshot struct {
	PID         int
	ParentPID   int
	PGID        int
	SessionID   int
	StartToken  string
	ScopeMarked bool
	Zombie      bool
}

func validateOwnedProcessSnapshot(snapshot Snapshot) error {
	if snapshot.PGID <= 1 || snapshot.SessionID <= 1 || snapshot.StartToken == "" {
		return fmt.Errorf(
			"%w: owned process PID=%d has invalid PGID=%d SID=%d or missing start identity",
			scopeerr.ErrUnverifiableLaunch,
			snapshot.PID,
			snapshot.PGID,
			snapshot.SessionID,
		)
	}
	return nil
}
