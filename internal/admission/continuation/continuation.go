package continuation

import (
	"errors"
	"fmt"

	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// ContinuationConnectorContext derives the successor's execution constraint
// from the predecessor's immutable path binding. Gateway correlation belongs
// to each caller and is deliberately outside this rule. Legacy predecessors
// retain their existing continuation behavior.
func ContinuationConnectorContext(predecessor, requested *taskconnector.ConnectorContext) (*taskconnector.ConnectorContext, error) {
	if predecessor == nil || !predecessor.Project.IsPath() {
		return requested.Clone(), nil
	}
	if requested == nil {
		return predecessor.Clone(), nil
	}
	if requested.RootToken != predecessor.RootToken || requested.Project != predecessor.Project || !continuationWorkspaceMatches(requested.WorkspaceConstraint, predecessor.WorkspaceConstraint) || !requested.DevicePath.Equal(predecessor.DevicePath) {
		return nil, fmt.Errorf("continuation must preserve predecessor path binding: %w", task.ErrRequestConflict)
	}
	return requested.Clone(), nil
}

func continuationWorkspaceMatches(requested, predecessor *taskconnector.WorkspaceConstraint) bool {
	if requested == nil || predecessor == nil {
		return requested == predecessor
	}
	return *requested == *predecessor
}

// ContinuationCandidate keeps the source of the binding until the saved
// session has been resolved. The derived request alone loses that distinction.
type ContinuationCandidate struct {
	Request            taskspec.TaskRecord
	InheritedConnector bool
}

// ValidateContinuation constructs the exact successor identity and applies
// the shared static admission gate before any continuation recovery. The
// predecessor's immutable records decide provider compatibility and preserve
// its path execution constraint. The provider candidate is compiled in the
// successor's own launch scope, the one
// options.Profiles already carries. A predecessor environment is never a
// fallback.
func ValidateContinuation(options admissionstatic.StaticOptions, root string, predecessor taskspec.TaskRecord, predecessorMeta taskmeta.MetaRecord, prior *taskspec.PriorSession, candidate ContinuationCandidate) (taskspec.TaskRecord, error) {
	successor := candidate.Request
	binding, err := ContinuationConnectorContext(predecessor.ConnectorContext, successor.ConnectorContext)
	if err != nil {
		return taskspec.TaskRecord{}, taskspec.PredecessorConflict(err)
	}
	if successor.ConnectorContext == nil && binding != nil {
		return taskspec.TaskRecord{}, taskspec.PredecessorConflict(fmt.Errorf("continuation is missing predecessor path binding: %w", task.ErrRequestConflict))
	}
	if err = successor.ConnectorContext.Validate(successor.Origin, successor.CanonicalCwd); err != nil {
		// The gateway origin always belongs to the caller, even when
		// the path against which we check CWD came from the saved task.
		if candidate.InheritedConnector && (successor.Origin == nil || taskorigin.ValidateGatewayOrigin(*successor.Origin) == nil) {
			err = taskspec.PredecessorConflict(err)
		}
		return taskspec.TaskRecord{}, err
	}
	if prior == nil {
		return taskspec.TaskRecord{}, errors.New("predecessor session is unavailable")
	}
	priorCopy := *prior
	successor.PriorSession = &priorCopy
	if err := options.Catalog.ValidateContinuation(predecessor, predecessorMeta, successor); err != nil {
		return taskspec.TaskRecord{}, err
	}
	if err := admissionstatic.ValidateStatic(options, root, successor); err != nil {
		return taskspec.TaskRecord{}, err
	}
	return successor, nil
}
