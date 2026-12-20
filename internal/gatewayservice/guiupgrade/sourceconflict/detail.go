package sourceconflict

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type ConflictStage string

const (
	ConflictRetainedScope            ConflictStage = "retained_scope"
	ConflictRetainedTarget           ConflictStage = "retained_target"
	ConflictNoStartIntent            ConflictStage = "no_start_intent"
	ConflictMaintenancePendingIntent ConflictStage = "maintenance_pending_intent"
	ConflictRetryIntent              ConflictStage = "retry_intent"
	ConflictRetainedSource           ConflictStage = "retained_source"
	ConflictPendingSource            ConflictStage = "pending_source"
	ConflictCompletedSource          ConflictStage = "completed_source"
	ConflictChildSource              ConflictStage = "child_source"
	ConflictChildIdentity            ConflictStage = "child_identity"
	ConflictCurrentSource            ConflictStage = "current_source"
)

type ConflictCause string

const (
	ConflictScopeChanged              ConflictCause = "scope_changed"
	ConflictSelectedExecutableChanged ConflictCause = "selected_executable_changed"
	ConflictSavedSourceChanged        ConflictCause = "saved_source_changed"
	ConflictAcceptanceChanged         ConflictCause = "acceptance_changed"
	ConflictRuntimePATHChanged        ConflictCause = "runtime_path_changed"
)

// SourceConflictError names the actual failed comparison, without private
// values. Unwrap preserves the existing request-conflict sentinel and mapper.
type SourceConflictError struct {
	stage ConflictStage
	cause ConflictCause
}

func NewSourceConflict(stage ConflictStage, cause ConflictCause) error {
	return &SourceConflictError{stage: stage, cause: cause}
}

func (*SourceConflictError) Error() string { return "gateway GUI upgrade source conflict" }
func (*SourceConflictError) Unwrap() error { return task.ErrRequestConflict }

type SourceConflictDetail struct {
	Stage ConflictStage `json:"stage"`
	Cause ConflictCause `json:"cause"`
}

// ConflictDetail refuses ambiguous comparisons and independent faults.
func ConflictDetail(err error) *SourceConflictDetail {
	var first *SourceConflictError
	if !errors.As(err, &first) || !prooferr.AllErrorCauses(err, func(cause error) bool { return prooferr.DecisionIs(cause, task.ErrRequestConflict) }) {
		return nil
	}
	ambiguous := prooferr.AnyErrorNode(err, func(node error) bool {
		var conflict *SourceConflictError
		return errors.As(node, &conflict) && (conflict.stage != first.stage || conflict.cause != first.cause)
	})
	if ambiguous {
		return nil
	}
	return &SourceConflictDetail{Stage: first.stage, Cause: first.cause}
}

func (d SourceConflictDetail) ValidPair() bool {
	switch d.Stage {
	case ConflictRetainedScope:
		return d.Cause == ConflictScopeChanged
	case ConflictRetainedTarget:
		return d.Cause == ConflictSelectedExecutableChanged
	case ConflictNoStartIntent, ConflictMaintenancePendingIntent, ConflictRetryIntent:
		return d.Cause == ConflictSavedSourceChanged || d.Cause == ConflictSelectedExecutableChanged
	case ConflictRetainedSource, ConflictPendingSource, ConflictCompletedSource, ConflictChildSource, ConflictCurrentSource:
		return d.Cause == ConflictSavedSourceChanged
	case ConflictChildIdentity:
		return d.Cause == ConflictScopeChanged || d.Cause == ConflictAcceptanceChanged || d.Cause == ConflictRuntimePATHChanged
	default:
		return false
	}
}
