// Package taskuse binds an immutable task to its exact workspace reservation and turn evidence.
package taskuse

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
)

// TaskSubject is the canonical capture subject for one immutable task request.
func TaskSubject(request taskspec.TaskRecord) (usecontract.Subject, error) {
	data, err := controlrecord.MarshalCanonical(request)
	if err != nil {
		return usecontract.Subject{}, err
	}
	return usecontract.Subject{Kind: usecontract.SubjectTask, ID: request.TaskID, SHA256: taskdigest.ComputeSHA256(data)}, nil
}

// TurnUse resolves the reservation bound by task.json for a prelaunch
// baseline. The journal additionally requires that use to be open with this
// task's capture obligation before it accepts the baseline.
func TurnUse(ctx context.Context, resource *workspaceresource.Resource, request taskspec.TaskRecord) (usecontract.Reservation, usecontract.Subject, error) {
	binding := request.Workspace
	if binding == nil || binding.ID != resource.Request().WorkspaceID {
		return usecontract.Reservation{}, usecontract.Subject{}, taskfault.ErrIdentityMismatch
	}
	reservation, err := resource.ReservationAt(ctx, binding.Reservation)
	if task.RecordAbsent(err) {
		return usecontract.Reservation{}, usecontract.Subject{}, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	if err != nil {
		return usecontract.Reservation{}, usecontract.Subject{}, err
	}
	admission := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: request.TaskID, SHA256: binding.RequestSHA256}
	if reservation.Subject != admission {
		return usecontract.Reservation{}, usecontract.Subject{}, taskfault.ErrIdentityMismatch
	}
	subject, err := TaskSubject(request)
	if err != nil {
		return usecontract.Reservation{}, usecontract.Subject{}, err
	}
	return reservation, subject, nil
}

// CaptureTurnBaseline resolves the baseline for one capture operation. Only a
// task capture elected for the open use's capture purpose has a turn; other
// subjects report applies=false. A nil baseline means none was recorded.
func CaptureTurnBaseline(ctx context.Context, resource *workspaceresource.Resource, request workspace.OperationRequest) (applies bool, baseline *capturecontract.TurnBaseline, resultErr error) {
	if request.Kind != workspace.OperationCapture || request.Subject.Kind != usecontract.SubjectTask {
		return false, nil, nil
	}
	reservation, err := resource.Reservation(ctx)
	if err != nil {
		return true, nil, err
	}
	obligation, err := resource.CaptureObligation(ctx, reservation.Sequence)
	if err != nil {
		return true, nil, err
	}
	reference, err := resource.AssociatedOperation(ctx, obligationrecord.CapturePurpose(reservation.Sequence))
	if err != nil {
		return true, nil, err
	}
	if obligation.Subject != request.Subject || reference.OperationID != request.OperationID {
		return true, nil, taskfault.ErrIdentityMismatch
	}
	recorded, err := resource.TurnBaseline(ctx, reservation.Sequence)
	if task.RecordAbsent(err) {
		return true, nil, nil
	}
	if err != nil {
		return true, nil, err
	}
	if recorded.Subject != request.Subject {
		return true, nil, taskfault.ErrIdentityMismatch
	}
	return true, &recorded, nil
}

// ManagedBaselineRef names the owned tree ref for one turn baseline.
func ManagedBaselineRef(rootID, workspaceID string, sequence uint64) string {
	return fmt.Sprintf("refs/delegate/%s/workspaces/%s/baselines/%020d", rootID, workspaceID, sequence)
}
