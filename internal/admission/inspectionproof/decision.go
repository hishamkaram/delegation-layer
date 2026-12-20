package inspectionproof

import (
	"context"
	"encoding/json"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionlifetime"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/journalfault"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// evaluateInspectionAdmission is the sole authority for turning immutable
// inspection records into an admission decision. It is observational: native
// lifetime recovery, supervisor cleanup, and queue maintenance are separate
// operations and cannot change a decision made from durable proof.
func evaluateInspectionAdmission(ctx context.Context, operation *inspectionop.Operation) (inspectionAdmissionEvaluation, error) {
	if ctx == nil {
		return inspectionAdmissionEvaluation{}, context.Canceled
	}
	if operation == nil {
		return inspectionAdmissionEvaluation{}, task.ErrEvidenceFault
	}
	result, succeeded, err := operation.ReadWorkerResultContext(ctx)
	if task.RecordAbsent(err) {
		return inspectionAdmissionEvaluation{decision: inspectionAdmissionPending}, nil
	}
	if err != nil {
		return inspectionAdmissionEvaluation{}, err
	}
	if !succeeded {
		return inspectionAdmissionEvaluation{decision: inspectionAdmissionUnavailable, recorded: true}, nil
	}
	if result == nil || result.Reason != inspectioncontract.ResultEligible {
		return inspectionAdmissionEvaluation{}, task.ErrEvidenceFault
	}
	ready, err := inspectionlifetime.SuccessfulInspectionLifetimeEvidence(ctx, operation)
	if err != nil {
		return inspectionAdmissionEvaluation{}, err
	}
	if !ready {
		return inspectionAdmissionEvaluation{decision: inspectionAdmissionPending, recorded: true}, nil
	}
	facts, err := operation.ReadProofContext(ctx)
	if err != nil {
		return inspectionAdmissionEvaluation{}, err
	}
	return inspectionAdmissionEvaluation{
		decision: inspectionAdmissionEligible,
		facts:    facts,
		recorded: true,
	}, nil
}

func RecordedInspectionFacts(ctx context.Context, operation *inspectionop.Operation) (json.RawMessage, bool, bool, error) {
	evaluation, err := evaluateInspectionAdmission(ctx, operation)
	if err != nil {
		return nil, evaluation.recorded, false, journalfault.MarkRead(err)
	}
	switch evaluation.decision {
	case inspectionAdmissionPending:
		return nil, evaluation.recorded, false, nil
	case inspectionAdmissionEligible:
		return evaluation.facts, true, true, nil
	case inspectionAdmissionUnavailable:
		return nil, true, true, admissionfailure.ErrInspectionWorkerUnavailable
	default:
		return nil, evaluation.recorded, false, task.ErrEvidenceFault
	}
}
