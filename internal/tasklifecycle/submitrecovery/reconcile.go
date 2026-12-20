package submitrecovery

import (
	"context"
	"errors"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/receiptmatch"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/staged"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
)

func ReconcileSubmitted(root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, submit *tasksubmit.SubmitRecord, options superroute.SupervisorOptions) (result submissionresult.SubmissionResult) {
	return ReconcileSubmittedContext(context.Background(), root, td, req, meta, submit, options)
}

func ReconcileSubmittedContext(ctx context.Context, root string, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, submit *tasksubmit.SubmitRecord, options superroute.SupervisorOptions) (result submissionresult.SubmissionResult) {
	supervisorOptions := supervisorenv.OptionsWithEnvironment(options.Options, meta.Environment)
	source, err := supervisorbinding.NewSavedBindingSource(req.RootID, infrabinding.SavedBindingTaskSubmission, td.TaskID, "", submit.Supervisor)
	if err != nil {
		return submissionresult.Failed(submissionresult.SubmissionClient, err)
	}
	options.Options = supervisorOptions
	client, err := options.SavedClient(ctx, root, submit.Supervisor, source)
	if err != nil {
		return submissionresult.Failed(submissionresult.SubmissionClient, supervisorprivateadmission.ClosePrivateAdmissionTransition(client, err))
	}
	defer func() { supervisorclient.CloseMaintenance(client, result.Err()) }()
	_, _, spec, metaHash, hashErr := td.PreparedIdentity()
	if hashErr != nil {
		return submissionresult.Failed(submissionresult.SubmissionRecords, hashErr)
	}
	receipt, receiptErr := td.ReadSupervisorReceipt()
	if receiptErr != nil && !task.RecordAbsent(receiptErr) {
		return submissionresult.Failed(submissionresult.SubmissionRecords, receiptErr)
	}
	observation, reconcileErr := client.Reconcile(ctx, queueidentity.TaskIdentity(req, meta, spec, metaHash, receipt))
	if observation.Matched && observation.State == queueprotocol.StateStashed {
		var recoverErr error
		observation, recoverErr = staged.RecoverStagedSubmission(ctx, root, td, client, observation)
		reconcileErr = errors.Join(reconcileErr, recoverErr)
	}
	// The receipt is proven before anything is projected, so its failed
	// proof, like the recovery's, leaves no row or liveness behind.
	var durableReceiptErr error
	if observation.Matched && !errors.Is(reconcileErr, prooferr.ErrUncertainDurability) {
		durableReceiptErr = receiptmatch.RequireDurableSupervisorReceipt(td, observation)
		reconcileErr = errors.Join(reconcileErr, durableReceiptErr)
	}
	if errors.Is(reconcileErr, prooferr.ErrUncertainDurability) {
		return submissionresult.Uncertain(observation, reconcileErr)
	}
	response := &result.Observation
	response.Supervisor = queueview.DescribeSupervisor(observation)
	response.LivenessObserved, response.AdmissionObserved = true, true
	response.Liveness = queueview.LivenessFromQueue(observation.State)
	response.Pending = projected.ObservedPending(observation)
	if observation.Matched && durableReceiptErr == nil {
		response.Admission = task.AdmissionAdmitted
	} else {
		response.Admission = task.AdmissionUnknown
	}
	if reconcileErr != nil {
		result.Stage, result.Failure = submissionresult.SubmissionObservation, reconcileErr
		return result
	}
	return result
}
