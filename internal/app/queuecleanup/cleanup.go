package queuecleanup

import (
	"context"

	admissionterminal "github.com/hishamkaram/delegation-layer/internal/admission/terminal"
	"github.com/hishamkaram/delegation-layer/internal/app/custody"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	supervisorcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/cleanup"
	workspacesupervisor "github.com/hishamkaram/delegation-layer/internal/workspaces/supervisor"
)

func New() *supervisorcleanup.Cleanup {
	return WithReporter(nil)
}

// inspectionCustodyEvidence keeps the native inspection evidence policy and
// adds the custody release of a canonically closed inspection lifetime.
type inspectionCustodyEvidence struct {
	admissionterminal.TerminalEvidence
	report func(error)
}

var _ supervisorcleanup.InspectionCustody = inspectionCustodyEvidence{}

func (e inspectionCustodyEvidence) PrepareVerifiedLifetime(ctx context.Context, operation *inspectionop.Operation) error {
	return custody.Release(ctx, operation, e.report)
}

func (inspectionCustodyEvidence) AuthorizeInspectionRemoval(ctx context.Context, operation *inspectionop.Operation) (bool, error) {
	pending, err := custody.PendingForRemoval(ctx, operation)
	return err == nil && !pending, err
}

func WithReporter(report func(error)) *supervisorcleanup.Cleanup {
	return supervisorcleanup.NewCleanup(inspectionCustodyEvidence{report: report}, workspacesupervisor.InspectPrivateOperation).WithDiagnosticReporter(report).WithWorkspaceRecovery(workspacesupervisor.RecoverPrivateOperation)
}
