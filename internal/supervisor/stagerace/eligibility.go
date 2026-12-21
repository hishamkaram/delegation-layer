// Package stagerace decides when a stale Stashed observation can be checked again.
package stagerace

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// CanReobserve allows only an unknown queue observation after a clean release.
// Both receipt callbacks run on a confirmed Stashed row. A failure there is a
// failed commit or launch attempt, even if the callback reports ErrUnknown.
func CanReobserve(state protocol.State, pending bool, err error) bool {
	if state == protocol.StateStashed || pending || prooferr.HasCleanup(err) {
		return false
	}
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		return prooferr.ExactCause(cause, protocol.ErrUnknown)
	})
}
