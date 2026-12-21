package generationhistory

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// ResolveWithLock shares the same history decision
// with callers already holding the supervisor lock. The caller must retain a
// shared or exclusive supervisor lease for the entire observation.
func ResolveWithLock(ctx context.Context, stateRoot string, saved supervisorref.SupervisorRef) (supervisorref.SupervisorRef, bool, error) {
	return generationfacts.Resolve(ctx, stateRoot, saved, generationphase.General)
}

// Complete reports whether the published generation
// has completed every transition and recovery phase. Observation of a live
// predecessor does not authorize submissions, repair, or terminal cleanup.
func Complete(stateRoot string, binding supervisorref.SupervisorRef) (bool, error) {
	return generationfacts.Complete(stateRoot, binding, false)
}
