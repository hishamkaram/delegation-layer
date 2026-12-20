package release

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"

	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
)

// CheckRepeatedRelease decides a release that found the occurrence already
// released. The same kind and reference is an idempotent repeat; anything else
// conflicts with the immutable stored release.
func CheckRepeatedRelease(stored, requested scheduleoccurrence.Release) error {
	if stored.Kind == requested.Kind && stored.Ref == requested.Ref {
		return nil
	}
	return fmt.Errorf("%w: occurrence was already released as %s", contract.ErrConflict, stored.Kind)
}
