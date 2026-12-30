package stoprecord

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordbudget"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// StopCauseAutomaticAbandonment permanently closes admission for a task that
// the lifecycle owner proved never started. It is neither a user cancellation
// nor an expired execution budget.
const StopCauseAutomaticAbandonment = "automatic-abandonment"

// StopCauseUser is a stop a person or their agent asked for.
const StopCauseUser = "user"

// PermanentLaunchRefusalCause excludes budget requests: their deadline alone
// does not revoke launch permission for an otherwise unstarted task.
func PermanentLaunchRefusalCause(cause string) bool {
	return cause == StopCauseUser || cause == StopCauseAutomaticAbandonment
}

func ValidateStopRequestID(id string) error {
	if id == "budget" || id == silencepolicy.StopCauseOutputSilence {
		return nil
	}
	return recordid.ValidateTaskID(id)
}

func ValidateStopRequestRecord(r *StopRequestRecord) error {
	if r == nil {
		return errors.New("nil stop request")
	}
	if err := task.ValidateBoundRecord(r.SchemaVersion, r.RootID, r.TaskID, r.SpecSHA256, r.MetaSHA256); err != nil {
		return err
	}
	if err := ValidateStopRequestID(r.RequestID); err != nil {
		return err
	}
	if r.NumericTaskID != nil && *r.NumericTaskID < 0 {
		return recordfault.ErrIdentityMismatch
	}
	if r.Label != "delegate:"+r.RootID+":"+r.TaskID {
		return recordfault.ErrIdentityMismatch
	}
	budget, err := recordbudget.Decode(r.BudgetNanos, r.BudgetUnlimited)
	if err != nil {
		return prooferr.Classify(recordfault.ErrIdentityMismatch, fmt.Errorf("stop request budget: %w", err))
	}
	if err := supervisorref.ValidateFreshSupervisorRef(r.Supervisor); err != nil {
		return err
	}
	if err := validateStopDeadline(r, budget); err != nil {
		return err
	}
	return recordtime.Validate(r.RequestedAt)
}

// ExecutionBudget decodes the task budget bound into a stop request.
func (r *StopRequestRecord) ExecutionBudget() (policy.ExecutionBudget, error) {
	if r == nil {
		return policy.ExecutionBudget{}, errors.New("nil stop request")
	}
	return recordbudget.Decode(r.BudgetNanos, r.BudgetUnlimited)
}

// validateStopDeadline binds the cause to its deadline. An unlimited budget
// has no budget deadline, so it never authorizes a budget stop; user,
// abandonment and output-silence stops remain valid.
func validateStopDeadline(r *StopRequestRecord, budget policy.ExecutionBudget) error {
	switch r.Cause {
	case "budget", silencepolicy.StopCauseOutputSilence:
		if r.RequestID != r.Cause || (r.Cause == "budget" && budget.Unlimited()) {
			return recordfault.ErrIdentityMismatch
		}
		return recordtime.Validate(r.Deadline)
	case StopCauseAutomaticAbandonment:
		if r.NumericTaskID != nil {
			return recordfault.ErrIdentityMismatch
		}
		fallthrough
	case StopCauseUser:
		if silencepolicy.IsDeadlineStopCause(r.RequestID) || r.Deadline != "" {
			return recordfault.ErrIdentityMismatch
		}
		return nil
	default:
		return recordfault.ErrInvalidEnum
	}
}

func validateStopEvidence(schema int, root, id, spec, meta, label, digest string, ref *supervisorref.SupervisorRef, numeric *int64) error {
	if err := task.ValidateBoundRecord(schema, root, id, spec, meta); err != nil {
		return err
	}
	if label != "delegate:"+root+":"+id || ref == nil || numeric == nil || *numeric < 0 {
		return recordfault.ErrIdentityMismatch
	}
	if err := supervisorref.ValidateFreshSupervisorRef(*ref); err != nil {
		return err
	}
	return taskdigest.ValidateSHA256(digest)
}

func ValidateStopReplyRecord(r *StopReplyRecord) error {
	if r == nil {
		return errors.New("nil stop reply")
	}
	if err := validateStopEvidence(r.SchemaVersion, r.RootID, r.TaskID, r.SpecSHA256, r.MetaSHA256, r.Label, r.RequestSHA256, r.Supervisor, r.NumericTaskID); err != nil {
		return err
	}
	if err := ValidateStopRequestID(r.RequestID); err != nil {
		return err
	}
	if r.Action != "kill" && r.Action != "remove" && r.Action != "terminate" {
		return fmt.Errorf("invalid stop action: %w", recordfault.ErrInvalidEnum)
	}
	return recordtime.Validate(r.RepliedAt)
}

func ValidateStopObservedRecord(r *StopObservedRecord) error {
	if r == nil {
		return errors.New("nil stop observation")
	}
	if err := validateStopEvidence(r.SchemaVersion, r.RootID, r.TaskID, r.SpecSHA256, r.MetaSHA256, r.Label, r.RequestSHA256, r.Supervisor, r.NumericTaskID); err != nil {
		return err
	}
	if err := ValidateStopRequestID(r.RequestID); err != nil {
		return err
	}
	switch r.State {
	case "queued", "running", "ended":
	default:
		return recordfault.ErrInvalidEnum
	}
	if r.Terminated != (r.State == "ended") {
		return recordfault.ErrIdentityMismatch
	}
	return recordtime.Validate(r.ObservedAt)
}
