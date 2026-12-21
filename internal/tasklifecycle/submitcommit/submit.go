package submitcommit

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorrunneridentity "github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	supervisorsubmission "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"
)

func SubmitWithClient(td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, client *pueue.Client, runner string, reservation *taskdir.SubmissionReservation) submissionresult.SubmissionResult {
	return SubmitWithClientContext(context.Background(), td, req, meta, client, runner, reservation)
}

func SubmitWithClientContext(ctx context.Context, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, client *pueue.Client, runner string, reservation *taskdir.SubmissionReservation) submissionresult.SubmissionResult {
	result := submissionresult.SubmissionResult{Stage: submissionresult.SubmissionObservation}
	if err := td.RequireTaskLaunchPermissionContext(ctx); err != nil {
		result.Failure = err
		return result
	}
	response := &result.Observation
	root := filepath.Clean(filepath.Dir(filepath.Dir(td.Dir)))
	ownership, err := supervisorrunneridentity.RunnerOwnershipForTaskContext(ctx, root, td, meta)
	if err != nil {
		result.Failure = err
		return result
	}
	commit := func(observation queueobservation.Observation) error {
		receipt, receiptErr := observation.Receipt()
		if receiptErr != nil {
			return receiptErr
		}
		return td.RecordSupervisorReceiptContext(ctx, *receipt)
	}
	observation, err := client.SubmitStagedWithGate(ctx, reservation, queueprotocol.Launch{
		RunnerExecutable: runner,
		RootPath:         root,
		Supervised:       ownership == taskmeta.RunnerOwnershipManaged,
	}, supervisorsubmission.SubmissionGate(root), commit)
	if err != nil && reservation.PublicationFailed() {
		// The submission marker was refused or not proven: the failure
		// belongs to the reservation, and no add started.
		return submissionresult.Failed(submissionresult.SubmissionPermit, err)
	}
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		// A matched row beside a failed proof, such as an unproven receipt,
		// establishes no admission or liveness; pending ownership is kept
		// and the inspection is not reread. Status repairs it later.
		return submissionresult.Uncertain(observation, err)
	}
	response.Supervisor = queueview.DescribeSupervisor(observation)
	response.LivenessObserved, response.AdmissionObserved = true, true
	response.Liveness = queueview.LivenessFromQueue(observation.State)
	response.Pending = projected.ObservedPending(observation)
	if observation.Matched {
		// A matched Stashed row proves supervisor acceptance. The staged commit
		// publishes its exact receipt before enqueue, so a commit or enqueue
		// failure leaves recoverable work that status can safely resume.
		response.Admission = task.AdmissionAdmitted
	} else {
		response.Admission = task.AdmissionUnknown
	}
	if req != nil && meta != nil {
		inspection, inspectErr := td.InspectPublicationContext(ctx)
		response.Inspection = inspection
		err = errors.Join(err, inspectErr)
	}
	if err != nil {
		result.Failure = err
		return result
	}
	return result
}
