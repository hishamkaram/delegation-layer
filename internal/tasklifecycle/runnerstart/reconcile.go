package runnerstart

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/receiptmatch"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
)

func ReconcileRunner(ctx context.Context, root string, response *projected.Observation, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, options superroute.SupervisorOptions) (client *pueue.Client, observation queueobservation.Observation, resultErr error) {
	submit, err := td.ReadSubmission()
	if err != nil {
		return nil, queueobservation.Observation{}, err
	}
	source, err := supervisorbinding.NewSavedBindingSource(req.RootID, infrabinding.SavedBindingTaskSubmission, td.TaskID, "", submit.Supervisor)
	if err != nil {
		return nil, queueobservation.Observation{}, err
	}
	client, err = options.SavedClient(ctx, root, submit.Supervisor, source)
	if err != nil {
		return nil, queueobservation.Observation{}, supervisorprivateadmission.ClosePrivateAdmissionTransition(client, err)
	}
	defer func(owner *pueue.Client) {
		if resultErr != nil {
			supervisorclient.CloseMaintenance(owner, resultErr)
			client = nil
		}
	}(client)
	spec, metaHash, err := preparedHashes(td)
	if err != nil {
		return nil, queueobservation.Observation{}, err
	}
	receipt, receiptErr := td.ReadSupervisorReceipt()
	if receiptErr != nil && !task.RecordAbsent(receiptErr) {
		return nil, queueobservation.Observation{}, receiptErr
	}
	// This runner owns startup until its finite caller deadline; a short
	// watcher timeout must not abandon the admitted task. Keep the original
	// client for stop control and migration cleanup.
	observer := client
	if deadline, bounded := ctx.Deadline(); bounded {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, queueobservation.Observation{}, context.DeadlineExceeded
		}
		observer, err = client.WithObservationTimeout(remaining)
		if err != nil {
			return nil, queueobservation.Observation{}, err
		}
	}
	observation, reconcileErr := observer.Reconcile(ctx, queueidentity.TaskIdentity(req, meta, spec, metaHash, receipt))
	response.Supervisor = queueview.DescribeSupervisor(observation)
	response.LivenessObserved, response.AdmissionObserved = true, true
	response.Liveness = queueview.LivenessFromQueue(observation.State)
	response.Pending = projected.ObservedPending(observation)
	if !observation.Matched {
		response.Admission = task.AdmissionUnknown
		if reconcileErr == nil {
			reconcileErr = queueprotocol.ErrUnknown
		}
		return client, observation, reconcileErr
	}
	receiptErr = receiptmatch.RequireDurableSupervisorReceipt(td, observation)
	if receiptErr == nil {
		response.Admission = task.AdmissionAdmitted
	} else {
		response.Admission = task.AdmissionUnknown
	}
	reconcileErr = errors.Join(reconcileErr, receiptErr)
	return client, observation, reconcileErr
}

func preparedHashes(td *taskdir.TaskDir) (string, string, error) {
	_, _, spec, metaHash, err := td.PreparedIdentity()
	return spec, metaHash, err
}
