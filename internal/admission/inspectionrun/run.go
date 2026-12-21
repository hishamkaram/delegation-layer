package inspectionrun

import (
	"context"
	"encoding/json"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/observation"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/journalfault"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/stagecleanup"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func RunInspection(operation *inspectionop.Operation, supervisor *pueue.Client, runner, root string, reportStageCleanup func(error)) (json.RawMessage, time.Time, error) {
	return RunInspectionContext(context.Background(), operation, supervisor, runner, root, reportStageCleanup)
}

// RunInspectionContext admits operation. reportStageCleanup receives a
// submission's stage cleanup failure; it is required.
func RunInspectionContext(parent context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, runner, root string, reportStageCleanup func(error)) (json.RawMessage, time.Time, error) {
	if parent == nil {
		return nil, time.Time{}, context.Canceled
	}
	if err := stagecleanup.RequireReporter(reportStageCleanup); err != nil {
		return nil, time.Time{}, err
	}
	deadline := operation.Deadline()
	var ctx context.Context
	var cancel context.CancelFunc
	if time.Now().Before(deadline) {
		ctx, cancel = context.WithDeadline(parent, deadline)
	} else {
		// A completed operation remains replayable after its immutable deadline.
		// Give that local proof read one bounded recovery window without renewing
		// the operation or permitting new external work.
		ctx, cancel = context.WithTimeout(parent, supervisortimeout.InspectionStatusWatchdog)
	}
	defer cancel()
	recordedFacts, _, terminal, recordedErr := inspectionproof.RecordedInspectionFacts(ctx, operation)
	if recordedErr != nil {
		// A failed proof keeps its cause even when the deadline also ended
		// the read: the retry repeats the proof, it is not an expiry.
		if prooferr.DecisionIs(recordedErr, context.DeadlineExceeded) && journalfault.WaitOnly(recordedErr) && operation.Expired(time.Now()) {
			return nil, deadline, inspectioncontract.ErrAdmissionExpired
		}
		return nil, deadline, recordedErr
	}
	if terminal {
		// A validated worker result and independent empty-scope termination are
		// durable admission facts. They remain replayable after a crash even
		// when ordinary task creation had not happened before the inspection
		// deadline.
		return recordedFacts, deadline, nil
	}
	if operation.Expired(time.Now()) {
		return nil, deadline, inspectioncontract.ErrAdmissionExpired
	}
	submission, err := inspectionqueue.SubmitOnce(ctx, operation, supervisor, runner, root, reportStageCleanup)
	if err != nil {
		return nil, deadline, admissionfailure.AnnotateMissingInspectionStage("submitting inspection", err)
	}
	facts, err := observation.Await(ctx, operation, supervisor, submission, reportStageCleanup)
	if err != nil {
		facts, err = observation.AfterDeadline(parent, operation, supervisor, err)
		if err != nil {
			return nil, deadline, admissionfailure.AnnotateMissingInspectionStage("awaiting inspection", err)
		}
		return facts, deadline, nil
	}
	return facts, deadline, nil
}
