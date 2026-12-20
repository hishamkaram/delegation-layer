package migrationhistory

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Connected(ctx context.Context, stateRoot string, saved, current supervisorref.SupervisorRef) (bool, error) {
	history, found, err := Read(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	if err != nil || !found {
		return false, err
	}
	return history.Connected(ctx, saved, current)
}

// ContainsSuccessor proves that the exact completed
// binding was published as a successor in settled migration history. It does
// not walk predecessor edges. Callers use Connected
// for that canonical relationship check when a predecessor record exists.
func ContainsSuccessor(ctx context.Context, stateRoot string, current supervisorref.SupervisorRef) (bool, error) {
	if ctx == nil {
		return false, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	history, found, err := Read(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	if err != nil || !found {
		return false, err
	}
	return history.ContainsSuccessor(ctx, current)
}
