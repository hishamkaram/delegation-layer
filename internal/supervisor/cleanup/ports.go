package cleanup

import (
	"context"
	"errors"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// InspectionEvidence supplies the inspection owner's durable closure decision.
// Recovery remains a separate operation, used only during evidence preparation.
type InspectionEvidence interface {
	ValidateLifetime(context.Context, *inspectionop.Operation, string, queuestatus.Job) error
	RecoverLifetime(context.Context, *inspectionop.Operation) error
	RecordedTerminal(context.Context, *inspectionop.Operation) (bool, error)
}

// InspectionCustody is an optional InspectionEvidence extension for the
// custody of an inspection's verified executables. Both methods run only after
// the row's lifetime evidence was validated, inside the operation's existing
// Close ownership. PrepareVerifiedLifetime releases a canonically closed
// lifetime's custody; ReleaseInspectionCustody calls it while no generation
// lease or queue identity is held. AuthorizeInspectionRemoval reports whether
// that custody is released; false or an error retains only this row, so a
// later pass retries the exact recorded pool.
type InspectionCustody interface {
	PrepareVerifiedLifetime(context.Context, *inspectionop.Operation) error
	AuthorizeInspectionRemoval(context.Context, *inspectionop.Operation) (bool, error)
}

// WorkspaceInspector dispatches an auxiliary label to its workspace journal.
// A false result leaves the label for the inspection journal owner. The
// reading says whether the caller acts on the answer, and so needs a
// predecessor-generation match proven durable, or only reports it.
type WorkspaceInspector func(context.Context, *taskdir.Store, grouprecord.GroupRequestRecord, string, queuestatus.Job, taskdir.ControlReading) (bool, error)

// WorkspaceRecovery enters the workspace lifecycle owner for one rowless
// operation under an existing maintenance fence. It grants no row removal.
type WorkspaceRecovery func(context.Context, *taskdir.Store, string) error

// Cleanup owns queue-row eligibility. Its evidence ports are immutable; queue
// mutation and leases remain owned by the existing supervisor client.
type Cleanup struct {
	report            func(error)
	inspection        InspectionEvidence
	workspace         WorkspaceInspector
	workspaceRecovery WorkspaceRecovery
	// custody is the evidence's optional InspectionCustody, resolved once.
	custody InspectionCustody
}

func NewCleanup(inspectionEvidence InspectionEvidence, workspaceEvidence WorkspaceInspector) *Cleanup {
	cleanup := &Cleanup{inspection: inspectionEvidence, workspace: workspaceEvidence}
	if custody, ok := inspectionEvidence.(InspectionCustody); ok {
		cleanup.custody = custody
	}
	return cleanup
}

// errInspectionCustodyPending retains a row whose verified executables may
// still be held in custody.
var errInspectionCustodyPending = errors.New("inspection custody release is pending")

// removalGate is the custody check applied to an ended inspection row after
// its terminal evidence was validated. Nil means no custody owner is installed.
func (c *Cleanup) removalGate() func(context.Context, *inspectionop.Operation) error {
	if c.custody == nil {
		return nil
	}
	return func(ctx context.Context, operation *inspectionop.Operation) error {
		released, err := c.custody.AuthorizeInspectionRemoval(ctx, operation)
		if err != nil {
			return err
		}
		if !released {
			return errInspectionCustodyPending
		}
		return nil
	}
}

// WithDiagnosticReporter binds immutable invocation telemetry without changing
// queue eligibility, leases or the evidence owner's removal policy.
func (c *Cleanup) WithDiagnosticReporter(report func(error)) *Cleanup {
	copy := *c
	copy.report = report
	return &copy
}

// WithWorkspaceRecovery binds the application-owned workspace recovery port.
func (c *Cleanup) WithWorkspaceRecovery(recover WorkspaceRecovery) *Cleanup {
	copy := *c
	copy.workspaceRecovery = recover
	return &copy
}
