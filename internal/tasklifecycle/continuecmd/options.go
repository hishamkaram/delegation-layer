package continuecmd

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
)

type ContinuationOptions struct {
	Dispatch dispatchscope.DispatchOptions
	// SuccessorTaskID is an optional caller-allocated identity for tracking an
	// in-flight admission. It grants no admission or compatibility authority.
	SuccessorTaskID string
	// PredecessorGuard selects canonical saved evidence before any continuation
	// mutation. Guarded callers supply a stable successor ID and fresh origin.
	PredecessorGuard *connectorselect.TaskSelection
}

type ContinuationPhase uint8

const (
	ContinueResolveRoot ContinuationPhase = iota
	ContinueLoadPredecessor
	ContinueWorkspace
	ContinueProvider
	ContinueValidation
	ContinueRunner
	ContinueSession
	ContinueGenerateID
	ContinueResources
)

type ContinuationResult struct {
	Root, RootID, PredecessorID string
	Workspace                   *workspacedescription.Description
	Mode                        providercontract.ContinuationMode
	// InteractionMode is empty until the successor's mode is settled.
	InteractionMode interactionmode.Mode
	SessionSource   sessionref.ContinuationSessionSource
	Runner          string
	Supervisor      *supervisorref.SupervisorRef
	Dispatch        *dispatchresult.DispatchResult
	// Resources is the continuation's initial invocation-local assessment;
	// a dispatched successor reports its own latest assessment instead.
	Resources *resourceadmission.Assessment
	Phase     ContinuationPhase
	Failure   error
}
