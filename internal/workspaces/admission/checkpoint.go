package admission

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wscapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	checkpointsettlement "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/settlement"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// ReconcileManagedCheckpointUse hands original's still-active reservation to
// ReconcileUse, the settlement owner, under a nonblocking use-owner lease.
// The reservation naming original's operation ID is authenticated before the
// lease and again under it: a forged binding is a fault even while another
// owner holds the lease. A clean absence, another use or clean owner
// contention is no work; any other read, lease or close fault is returned
// whole.
func ReconcileManagedCheckpointUse(ctx context.Context, store *taskdir.Store, original *workspaceoperation.Operation, deps wssubmission.OperationOptions) (reconciled bool, resultErr error) {
	resource, err := workspaceresource.LoadResource(ctx, store, original.Request().WorkspaceID)
	if err != nil {
		return false, err
	}
	held := &Admission{resource: resource}
	defer func() { resultErr = errors.Join(resultErr, held.closeAfter(store, resultErr)) }()
	if selected, selectErr := checkpointReservationActive(ctx, resource, original); selectErr != nil || !selected {
		return false, selectErr
	}
	owner, err := resource.TryAcquireUseOwner(ctx)
	held.owner = owner
	if wspending.UseOwnerContended(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if selected, selectErr := checkpointReservationActive(ctx, resource, original); selectErr != nil || !selected {
		return false, selectErr
	}
	return true, wscapture.ReconcileUse(ctx, store, resource, deps)
}

// checkpointReservationActive reports whether resource's active reservation
// names original's operation. Only a clean absence means no active use, and
// a reservation naming original's ID must carry its full settlement binding.
func checkpointReservationActive(ctx context.Context, resource *workspaceresource.Resource, original *workspaceoperation.Operation) (bool, error) {
	reservation, err := resource.Reservation(ctx)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if reservation.Subject.Kind != usecontract.SubjectOperation || reservation.Subject.ID != original.Request().OperationID {
		return false, nil
	}
	if err = checkpointsettlement.RequireManagedReservation(resource, reservation, original); err != nil {
		return false, err
	}
	return true, nil
}
