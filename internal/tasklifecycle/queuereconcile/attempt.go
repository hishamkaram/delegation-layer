package queuereconcile

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	taskdeferral "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/deferral"
	taskobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/observation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/admissioncleanup"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/receiptmatch"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/staged"
)

func ReconcileStatusWithClient(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, spec, metaHash string, client *pueue.Client, response *projected.Observation) (observation queueobservation.Observation, resultErr error) {
	return Attempt(ctx, root, td, req, meta, spec, metaHash, taskobservation.TaskSupervisorObservation{Client: client}, response)
}

func Attempt(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, spec, metaHash string, prepared taskobservation.TaskSupervisorObservation, response *projected.Observation) (observation queueobservation.Observation, resultErr error) {
	if ctx == nil {
		return queueobservation.Observation{}, context.Canceled
	}
	client := prepared.Client
	if client == nil {
		return queueobservation.Observation{}, task.ErrInvalidPermit
	}
	response.MaintenanceDeferred = prepared.MaintenanceDeferred
	response.MaintenanceError = prepared.MaintenanceError
	receipt, receiptErr := td.ReadSupervisorReceipt()
	if receiptErr != nil && !task.RecordAbsent(receiptErr) {
		return queueobservation.Observation{}, receiptErr
	}
	statusClient := client
	if supervisorroot.IsPrivateConfig(root, client.Binding().ConfigPath) {
		statusClient, receiptErr = client.WithObservationTimeout(pueue.PrivateStatusObservationTimeout)
		if receiptErr != nil {
			return queueobservation.Observation{}, receiptErr
		}
	}
	observation, reconcileErr := statusClient.ReconcileStatus(ctx, queueidentity.TaskIdentity(req, meta, spec, metaHash, receipt))
	if observation.Matched && observation.State == queueprotocol.StateStashed && !prepared.MaintenanceDeferred {
		var recoverErr error
		observation, recoverErr = observeStashedRecovery(ctx, root, td, statusClient, observation, response)
		reconcileErr = errors.Join(reconcileErr, recoverErr)
	}
	response.AdmissionObserved = true
	response.Pending = projected.ObservedPending(observation)
	if errors.Is(reconcileErr, prooferr.ErrUncertainDurability) {
		// A failed proof, such as a stashed recovery's, establishes no row,
		// identity, liveness or admission beside it, whatever receipt is
		// visible; only pending ownership stays.
		response.Admission = task.AdmissionUnknown
		return queueobservation.Observation{Pending: observation.Pending}, reconcileErr
	}
	response.Supervisor = queueview.DescribeSupervisor(observation)
	if observation.Matched {
		receiptErr := receiptmatch.ObserveSupervisorReceipt(td, observation)
		reconcileErr = errors.Join(reconcileErr, receiptErr)
		if receiptErr == nil {
			response.Admission = task.AdmissionAdmitted
		} else {
			response.Admission = task.AdmissionUnknown
		}
	} else {
		response.Admission = task.AdmissionUnknown
	}
	return observation, reconcileErr
}

func observeStashedRecovery(ctx context.Context, root string, td *taskdir.TaskDir, client *pueue.Client, observation queueobservation.Observation, response *projected.Observation) (queueobservation.Observation, error) {
	recovered, err := staged.RecoverStagedSubmission(ctx, root, td, client, observation)
	if admissioncleanup.Fault(err) || !taskdeferral.TaskMaintenanceCompletionRefused(err) {
		return recovered, err
	}
	// No enqueue was attempted. The actual read lease revalidates canonical
	// observability, including for an overlapping cached snapshot. This is a
	// fresh observation of the saved task, never a retry of its mutation.
	current, observeErr := client.ReconcileStatus(ctx, observation.Identity)
	if !current.Matched {
		observeErr = errors.Join(observeErr, queueprotocol.ErrUnknown)
	}
	if observeErr != nil {
		return current, errors.Join(err, observeErr)
	}
	response.MaintenanceDeferred = true
	response.MaintenanceError = errors.Join(response.MaintenanceError, err)
	return current, nil
}
