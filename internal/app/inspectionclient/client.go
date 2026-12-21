package inspectionclient

import (
	"context"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissioninspectionqueue "github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskreceiptwait "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/receiptwait"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Open(ctx context.Context, operation *inspectionop.Operation, supervised bool, binding inspectioncontract.Binding, options pueue.Options) (*pueue.Client, queueprotocol.InspectionIdentity, error) {
	// The argv marker is not launch authority by itself. Only the immutable
	// managed binding may consume the add receipt; custom and historical
	// bindings must prove their exact running row before they can claim start.
	if supervised && binding.RunnerOwnership == metarecord.RunnerOwnershipManaged {
		return Resume(ctx, operation, binding.Supervisor, options)
	}
	return Reconcile(ctx, operation, binding.Supervisor, options)
}

func Reconcile(ctx context.Context, operation *inspectionop.Operation, binding supervisorref.SupervisorRef, options pueue.Options) (supervisor *pueue.Client, identity queueprotocol.InspectionIdentity, resultErr error) {
	// This worker is already a task started by the saved private supervisor.
	// Reopening that supervisor for lifecycle recovery would make every worker
	// contend for bootstrap/readiness controls and could never safely restart
	// the process that launched it. The worker only verifies and observes its
	// own recorded row; admission and status own recovery.
	supervisor, err := pueue.NewClient(binding, options)
	if err != nil {
		return nil, queueprotocol.InspectionIdentity{}, err
	}
	defer func(owner *pueue.Client) {
		if resultErr != nil {
			supervisorclient.CloseMaintenance(owner, resultErr)
			supervisor = nil
		}
	}(supervisor)
	identity, err = admissioninspectionqueue.InspectionIdentityContext(ctx, operation)
	if err != nil {
		return nil, queueprotocol.InspectionIdentity{}, err
	}
	// Admission and worker startup observe the same inspection deadline. Keep
	// the original client for stop control and ownership of migration cleanup.
	observer, err := supervisor.WithObservationTimeout(inspectioncontract.TimeoutForRevision(operation.Request().Binding.DefinitionRevision))
	if err != nil {
		return nil, queueprotocol.InspectionIdentity{}, err
	}
	observation, err := observer.ReconcileInspection(ctx, identity)
	if err != nil {
		return nil, queueprotocol.InspectionIdentity{}, err
	}
	if !observation.Matched || observation.Job.State != queueprotocol.StateRunning {
		return nil, queueprotocol.InspectionIdentity{}, admissionfailure.ErrInspectionWorkerUnavailable
	}
	if operation.Expired(time.Now()) {
		return nil, queueprotocol.InspectionIdentity{}, admissionfailure.ErrInspectionWorkerUnavailable
	}
	observedID := observation.Job.ID
	if err = admissioninspectionqueue.RequireInspectionReceipt(ctx, operation, observedID); err != nil {
		return nil, queueprotocol.InspectionIdentity{}, err
	}
	identity.NumericTaskID = &observedID
	return supervisor, identity, nil
}

// Resume consumes the numeric receipt persisted by
// the admission owner after Pueue accepted this exact immutable operation.
// The supervisor already started this process, so another queue-wide status
// scan cannot add launch authority and makes concurrent admission scale with
// the whole queue. Markerless custom and legacy workers retain conservative
// queue reconciliation through Reconcile.
func Resume(ctx context.Context, operation *inspectionop.Operation, binding supervisorref.SupervisorRef, options pueue.Options) (*pueue.Client, queueprotocol.InspectionIdentity, error) {
	if operation == nil {
		return nil, queueprotocol.InspectionIdentity{}, task.ErrEvidenceFault
	}
	receipt, err := waitInspectionSupervisorReceipt(ctx, operation)
	if err != nil {
		return nil, queueprotocol.InspectionIdentity{}, err
	}
	supervisor, err := pueue.NewClient(binding, options)
	if err != nil {
		return nil, queueprotocol.InspectionIdentity{}, err
	}
	identity := operation.Request().SupervisorIdentity()
	numericTaskID := *receipt.NumericTaskID
	identity.NumericTaskID = &numericTaskID
	return supervisor, identity, nil
}

func waitInspectionSupervisorReceipt(ctx context.Context, operation *inspectionop.Operation) (inspectioncontract.ReceiptRecord, error) {
	if ctx == nil || operation == nil {
		return inspectioncontract.ReceiptRecord{}, task.ErrEvidenceFault
	}
	for {
		receipt, err := operation.ReceiptContext(ctx)
		if err == nil {
			return receipt, nil
		}
		// Only a direct absence is polled; a failed proof of a present
		// receipt, even one carrying ENOENT, is returned for a retry.
		if !task.RecordAbsent(err) {
			return inspectioncontract.ReceiptRecord{}, err
		}
		timer := time.NewTimer(taskreceiptwait.RunnerReceiptPollInterval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return inspectioncontract.ReceiptRecord{}, prooferr.Classify(inspectioncontract.ErrAdmissionExpired, ctx.Err())
		case <-timer.C:
		}
	}
}
