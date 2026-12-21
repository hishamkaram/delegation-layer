package terminal

import (
	"context"
	"errors"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionlifetime"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
)

// TerminalEvidence adapts the canonical inspection workflow decisions to the
// supervisor's evidence port. It has no state and cannot authorize queue removal.
type TerminalEvidence struct{}

func (TerminalEvidence) ValidateLifetime(ctx context.Context, operation *inspectionop.Operation, id string, job queuestatus.Job) error {
	return inspectionlifetime.ValidateInspectionLifetime(ctx, operation, id, job)
}

func (TerminalEvidence) RecoverLifetime(ctx context.Context, operation *inspectionop.Operation) error {
	return inspectionlifetime.RecoverInspectionLifetime(ctx, operation)
}

func (TerminalEvidence) RecordedTerminal(ctx context.Context, operation *inspectionop.Operation) (bool, error) {
	_, _, terminal, err := inspectionproof.RecordedInspectionFacts(ctx, operation)
	if terminal && errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable) {
		return true, nil
	}
	return terminal, err
}
