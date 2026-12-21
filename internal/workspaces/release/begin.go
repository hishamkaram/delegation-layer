// Package release authorizes a workspace release against the reconciled reservation.
package release

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	wscapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	releasesettlement "github.com/hishamkaram/delegation-layer/internal/workspaces/release/settlement"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func BeginRelease(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, discard bool, budget time.Duration) (ack wsacknowledgement.ActionAcknowledgement, resultErr error) {
	if _, err := resource.Release(ctx); err == nil {
		ack = wsacknowledgement.ConfirmedAction("")
		return ack, releasesettlement.ReconcileRemoval(ctx, store, resource, deps, true)
	} else if !task.RecordAbsent(err) {
		return ack, err
	}
	if err := wscapture.ReconcileUse(ctx, store, resource, deps); err != nil {
		return ack, err
	}
	// Reconciliation may have completed a release capture whose reservation
	// closed before ReleaseRecord publication. Do not authorize another action.
	if authorized, err := wsacknowledgement.ReleaseAcknowledged(ctx, resource, discard); err != nil {
		return ack, err
	} else if authorized {
		ack = wsacknowledgement.ConfirmedAction("")
		return ack, releasesettlement.ReconcileRemoval(ctx, store, resource, deps, true)
	}
	id, err := randomid.NewTaskID()
	if err != nil {
		return ack, err
	}
	subject, err := resource.RecordReleaseAction(ctx, releasecontract.ReleaseAction{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, ID: id, Discard: discard, BudgetNanos: int64(budget)})
	if err != nil {
		return ack, err
	}
	reservation, err := resource.Reserve(ctx, subject)
	if err != nil {
		return ack, err
	}
	ack = wsacknowledgement.ConfirmedAction("")
	if err = resource.RecordReleaseCapture(ctx, reservation, subject); err != nil {
		return ack, err
	}
	return ack, wscapture.ReconcileUse(ctx, store, resource, deps)
}
