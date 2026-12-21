package residency

import (
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// RequirePersistentProcess verifies the resident incarnation. Native SSH logout
// survival on macOS is established by the acceptance gate, not this observation.
func RequirePersistentProcess(expected processidentity.ProcessRef) error {
	observed, err := processwatch.ObserveProcess(expected.PID())
	if err != nil {
		return err
	}
	same, err := processidentity.SameProcess(observed, expected)
	if err != nil {
		return err
	}
	if !same {
		return scopeerr.ErrInvalidRef
	}
	return nil
}
