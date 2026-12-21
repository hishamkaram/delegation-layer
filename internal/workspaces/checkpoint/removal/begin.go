// Package removal controls registration and observation of named checkpoint removal attempts.
package removal

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	wsacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	removalhead "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/internal/removal"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// BeginCheckpointRemoval removes one checkpoint's owned ref through a finite
// registered attempt after proving the original's canonical closure. An
// unfinished attempt is redriven and a qualified success is returned. With no
// attempt, or after a closed failed one, this explicit call registers a fresh
// finite request against the observed head before submitting it. Its root
// admission precedes journal and runtime preparation. The acknowledgement is authorized with the attempt that owns the
// removal: an existing registered head, the newly registered attempt, or a
// concurrent winner. ErrPending then reports that attempt still running.
func BeginCheckpointRemoval(ctx context.Context, store *taskdir.Store, deps wssubmission.OperationOptions, checkpointID string, budget time.Duration) (ack wsacknowledgement.ActionAcknowledgement, resultErr error) {
	control, cancel := wssubmission.Control(ctx, deps)
	defer cancel()
	original, err := wsbinding.LoadCheckpointCreation(control, store, checkpointID)
	if err != nil {
		return ack, err
	}
	defer func() { resultErr = errors.Join(resultErr, original.Close()) }()
	if _, err = qualification.QualifyCheckpoint(control, store, original); err != nil {
		return ack, err
	}
	head, err := removalhead.Reconcile(control, store, original, deps)
	if head.Count != 0 {
		ack = wsacknowledgement.ConfirmedAction(head.Attempt.OperationID)
	}
	if err != nil || (head.Receipt != nil && head.Receipt.Status != checkpointcontract.CheckpointUnavailable) {
		return ack, err
	}
	return removalhead.Register(control, store, original, deps, head.Count, budget)
}
