package candidate

import (
	"context"
	"encoding/json"

	admissioninspectionbinding "github.com/hishamkaram/delegation-layer/internal/admission/inspectionbinding"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	inspectionprobe "github.com/hishamkaram/delegation-layer/internal/inspection/probe"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
)

// Prepare resolves the saved candidate inside the armed execution budget.
type Prepare func(context.Context) (providercandidate.ProfileCandidate, error)

// Select defers all provider work until the probe's execution lifetime is armed.
func Select(record inspectioncontract.RequestRecord, models, taskCandidate Prepare) Prepare {
	return func(ctx context.Context) (providercandidate.ProfileCandidate, error) {
		if modelsOnly(record) {
			return models(ctx)
		}
		return taskCandidate(ctx)
	}
}

func modelsOnly(record inspectioncontract.RequestRecord) bool {
	return record.Binding.DefinitionRevision == providercontract.ModelsRevision
}

func Inspect(scope execution.PreflightScope, operation *inspectionop.Operation, record inspectioncontract.RequestRecord, prepare Prepare, facts *json.RawMessage) error {
	// Candidate preparation may perform the compiled attributes-only native
	// lookup. Keep it inside the armed lifetime so expiry owns its stop
	// boundary before any such work can block the worker.
	candidate, err := prepare(scope.Context())
	if err != nil {
		if taskretirement.PrunedOnly(err) {
			return inspectionresult.Failure(inspectionresult.PredecessorPrunedStage)
		}
		return inspectionresult.Cause("prepare-candidate", err)
	}
	if err = admissioninspectionbinding.ValidateInspectionCandidate(scope.Context(), operation, record.Task, candidate); err != nil {
		return inspectionresult.Cause("validate-candidate", err)
	}
	inspected, err := inspectionprobe.Inspect(scope, *candidate.Inspection)
	if err != nil {
		return inspectionresult.Cause("inspect-provider", err)
	}
	*facts = append((*facts)[:0], inspected...)
	if modelsOnly(record) {
		return nil
	}
	_, err = admissionprofile.FinalizeCandidate(candidate, record.Task, *facts)
	if err != nil {
		return inspectionresult.Cause("finalize-candidate", err)
	}
	return nil
}
