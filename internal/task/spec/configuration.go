package spec

import (
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/task/nativetimeout"
	"github.com/hishamkaram/delegation-layer/internal/task/recordbudget"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/task/workingdir"
)

// NormalizeRequestedConfig applies pure request defaults before immutable hashing.
// It leaves identity, brief, and execution-directory handling to the storage boundary.
// The budget has no default: RequestedConfig.Budget must be supplied, except
// that a legacy record carrying only a positive BudgetNanos is normalized to
// the equivalent canonical text.
func NormalizeRequestedConfig(r *TaskRecord) error {
	if r == nil {
		return errors.New("nil task record")
	}
	normalized := *r
	if err := normalizeRequestedConfig(&normalized); err != nil {
		return err
	}
	if err := policy.ValidateProvider(normalized.Provider); err != nil {
		return err
	}
	*r = normalized
	return nil
}

func normalizeRequestedConfig(r *TaskRecord) error {
	if r.RequestedConfig.PermissionIntent != nil {
		resolved, err := taskrequest.ResolveRequestedPermission(r.RequestedConfig)
		if err != nil {
			return err
		}
		r.RequestedConfig = resolved
	}
	if r.Mode == "" {
		r.Mode = r.RequestedConfig.Permission
		if r.Mode == "" {
			r.Mode = policy.DefaultMode
		}
	}
	if r.RequestedConfig.Permission == "" {
		r.RequestedConfig.Permission = r.Mode
	}
	if r.RequestedConfig.Budget == "" && r.BudgetNanos > 0 {
		r.RequestedConfig.Budget = time.Duration(r.BudgetNanos).String()
	}
	budget, err := policy.ParseExecutionBudget(r.RequestedConfig.Budget)
	if err != nil {
		return err
	}
	if r.BudgetNanos != 0 && r.BudgetNanos != budget.Nanos() {
		return errors.New("requested budget does not match budget_nanos")
	}
	r.BudgetNanos = budget.Nanos()
	r.RequestedConfig.Budget = budget.String()
	r.RequestedConfig.OutputSilenceTimeout, err = silencepolicy.NormalizeOutputSilenceTimeout(r.RequestedConfig.OutputSilenceTimeout)
	if err != nil {
		return err
	}
	r.RequestedConfig.NativeTimeout, err = nativetimeout.Normalize(r.Provider, r.RequestedConfig.NativeTimeout, budget)
	if err != nil {
		return err
	}
	_, err = taskrequest.ValidateSaved(r.RequestedConfig, r.Mode, r.BudgetNanos)
	return err
}

// ExecutionBudget returns the budget of a normalized request.
// RequestedConfig.Budget is the authority; BudgetNanos is its derived durable
// projection, zero for unlimited, and must agree with it.
func (r *TaskRecord) ExecutionBudget() (policy.ExecutionBudget, error) {
	if r == nil {
		return policy.ExecutionBudget{}, errors.New("nil task record")
	}
	return recordbudget.Saved(r.RequestedConfig.Budget, r.BudgetNanos)
}

func validateTaskConfiguration(r *TaskRecord) error {
	if r.CanonicalCwdBase64 != "" {
		return recordfault.ErrIdentityMismatch
	}
	if err := policy.ValidateProvider(r.Provider); err != nil {
		return err
	}
	budget, err := taskrequest.ValidateSaved(r.RequestedConfig, r.Mode, r.BudgetNanos)
	if err != nil {
		return err
	}
	if budget.Unlimited() && r.Origin != nil && r.Origin.Binding == "" {
		return fmt.Errorf("%w: unlimited execution requires a compact Gateway origin binding", policy.ErrInvalidBudget)
	}
	if err := taskrequest.ValidateNativeTimeout(r.Provider, r.RequestedConfig, budget); err != nil {
		return err
	}
	// Saved evidence outlives the execution directory. Fresh execution authority
	// additionally validates the current filesystem at the storage boundary.
	if !workingdir.IsCanonicalCwd(r.CanonicalCwd) {
		return errors.New("saved task cwd must be a clean absolute path")
	}
	return validatePriorSession(r)
}

func validatePriorSession(r *TaskRecord) error {
	if r.PriorSession == nil {
		return nil
	}
	prior := r.PriorSession
	if prior.Provider != r.Provider || !recordtext.Nonblank(prior.ConversationID) || prior.PredecessorTaskID == r.TaskID {
		return errors.New("invalid prior session binding")
	}
	return recordid.ValidateTaskID(prior.PredecessorTaskID)
}
