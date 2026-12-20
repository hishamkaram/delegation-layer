package generationhistory

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// EdgePublishedWithLock reports whether the exact
// predecessor-to-successor edge and successor binding are durable. Cleanup
// may still be pending. The caller must hold the state-root bootstrap lock.
func EdgePublishedWithLock(ctx context.Context, stateRoot string, predecessor, successor supervisorref.SupervisorRef) (bool, error) {
	if ctx == nil {
		return false, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !supervisorroot.IsPrivateConfig(stateRoot, predecessor.ConfigPath) || !supervisorroot.IsPrivateConfig(stateRoot, successor.ConfigPath) {
		return false, protocol.ErrConfiguration
	}
	if err := generationref.Validate(predecessor); err != nil {
		return false, err
	}
	if err := generationref.Validate(successor); err != nil {
		return false, err
	}
	current, found, err := bindingrecord.Read(stateRoot)
	if err != nil || !found {
		return false, err
	}
	if current != successor {
		return false, ctx.Err()
	}
	history, found, err := migrationhistory.Read(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	if err != nil || !found {
		return false, err
	}
	wantPredecessor := migrationrecord.ForBinding(predecessor)
	wantSuccessor := migrationrecord.ForBinding(successor)
	edgeFound, err := history.EdgeFound(ctx, wantPredecessor, wantSuccessor)
	if err != nil {
		return false, err
	}
	if !edgeFound {
		return false, ctx.Err()
	}
	// A published edge lets the caller commit its own records elsewhere, so
	// it is granted only proven and never beside a cancellation.
	if err = errors.Join(recordfile.Acknowledge(filepath.Join(stateRoot, privatepath.SupervisorDirectory)), ctx.Err()); err != nil {
		return false, err
	}
	return true, nil
}

// EdgeCompleteWithLock reports whether the exact
// published edge has also completed every private-generation cleanup phase.
// The caller must hold the state-root bootstrap lock for the whole observation.
func EdgeCompleteWithLock(ctx context.Context, stateRoot string, predecessor, successor supervisorref.SupervisorRef) (bool, error) {
	published, err := EdgePublishedWithLock(ctx, stateRoot, predecessor, successor)
	if err != nil || !published {
		return false, err
	}
	complete, err := Complete(stateRoot, successor)
	if err != nil || !complete {
		return false, err
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}
	return true, nil
}
