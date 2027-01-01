package result

import (
	"errors"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// OperationError is a settled operation's own failed verdict. Its identity is
// the operation and its persisted reason.
type OperationError struct {
	operationID string
	reason      string
}

// NewOperationError preserves the immutable operation and reason when projecting its failure.
func NewOperationError(operationID, reason string) *OperationError {
	return &OperationError{operationID: operationID, reason: reason}
}

func (e *OperationError) Error() string {
	if e.reason == "" {
		return "workspace operation failed"
	}
	return "workspace operation failed: " + e.reason
}

var ErrOperationResultUnavailable = errors.New("workspace operation ended without a result")

// SourceCwdUnavailableReason is the persisted reason of a provision that could
// not search the working directory it was asked to copy.
const SourceCwdUnavailableReason = "source_cwd_unavailable"

// SourceCwdUnavailable reports whether that verdict is the whole error.
func SourceCwdUnavailable(err error) bool {
	var failure *OperationError
	return errors.As(err, &failure) && failure.reason == SourceCwdUnavailableReason && prooferr.Explains(failure, err)
}

// Forget failure reasons whose recovery differs from the generic
// ForgetFailedReason. The forget worker persists them; descriptions derive
// each one's next action.
const (
	ForgetFailedReason         = "workspace_forget_failed"
	RefHiddenReason            = "workspace_ref_hidden"
	RefAbsenceUnprovableReason = "git_ref_absence_unprovable"
	inspectOwnedRefNextAction  = "inspect_owned_ref"
	upgradeGitNextAction       = "upgrade_git"
)

// FailedOperationNextAction is the supported next action of a failed
// operation's persisted reason, or empty when the reason names none.
func FailedOperationNextAction(reason string) string {
	switch reason {
	case RefHiddenReason:
		return inspectOwnedRefNextAction
	case RefAbsenceUnprovableReason:
		return upgradeGitNextAction
	default:
		return ""
	}
}

// WithoutRepeatedOperationFailure removes from descriptionErr each leaf that
// is the same operation failure actionErr already reports: the same
// operation and persisted reason. Every other fault, including a different
// operation's failure, is kept.
func WithoutRepeatedOperationFailure(descriptionErr, actionErr error) error {
	var reported *OperationError
	if descriptionErr == nil || !errors.As(actionErr, &reported) {
		return descriptionErr
	}
	remaining, _ := withoutOperationFailure(descriptionErr, *reported)
	return remaining
}

// withoutOperationFailure walks err's join tree and reports whether it
// removed anything. A wrapper is dropped only when everything it wraps is the
// reported failure; a wrapper around a partly repeated join is kept whole,
// since its other causes cannot be separated from its context.
func withoutOperationFailure(err error, reported OperationError) (error, bool) {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return withoutJoinedOperationFailure(err, joined.Unwrap(), reported)
	}
	if inner := errors.Unwrap(err); inner != nil {
		if remaining, _ := withoutOperationFailure(inner, reported); remaining == nil {
			return nil, true
		}
		return err, false
	}
	var failure *OperationError
	if errors.As(err, &failure) && *failure == reported {
		return nil, true
	}
	return err, false
}

func withoutJoinedOperationFailure(err error, causes []error, reported OperationError) (error, bool) {
	kept := make([]error, 0, len(causes))
	changed := false
	for _, cause := range causes {
		remaining, removed := withoutOperationFailure(cause, reported)
		changed = changed || removed
		if remaining != nil {
			kept = append(kept, remaining)
		}
	}
	if !changed {
		return err, false
	}
	return errors.Join(kept...), true
}

func Resolved(err error) bool {
	if err == nil {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !Resolved(cause) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		cause := wrapped.Unwrap()
		return cause != nil && Resolved(cause)
	}
	var failure *OperationError
	return errors.As(err, &failure) || errors.Is(err, ErrOperationResultUnavailable) || prooferr.DecisionIs(err, lifetimerecord.ErrLifetimeUnlaunched)
}
