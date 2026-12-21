package request

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/task/nativetimeout"
	"github.com/hishamkaram/delegation-layer/internal/task/recordbudget"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
)

func ValidateNativeTimeout(provider string, request TaskConfig, budget policy.ExecutionBudget) error {
	normalized, err := nativetimeout.Normalize(provider, request.NativeTimeout, budget)
	if err != nil {
		return err
	}
	if normalized != request.NativeTimeout {
		return errors.New("native timeout must be normalized")
	}
	return nil
}

func ValidateSaved(request TaskConfig, mode string, budgetNanos int64) (policy.ExecutionBudget, error) {
	if request.PermissionIntent != nil {
		resolved, err := request.PermissionIntent.Resolve()
		if err != nil {
			return policy.ExecutionBudget{}, err
		}
		if resolved != mode || request.Permission != resolved {
			return policy.ExecutionBudget{}, recordfault.ErrIdentityMismatch
		}
	}
	if normalized, err := silencepolicy.NormalizeOutputSilenceTimeout(request.OutputSilenceTimeout); err != nil {
		return policy.ExecutionBudget{}, err
	} else if normalized != request.OutputSilenceTimeout {
		return policy.ExecutionBudget{}, errors.New("output silence timeout must be normalized")
	}
	if mode == "" || request.Permission == "" || request.Permission != mode {
		return policy.ExecutionBudget{}, errors.New("requested permission must match the explicit task mode")
	}
	if err := policy.ValidateMode(mode); err != nil {
		return policy.ExecutionBudget{}, err
	}
	budget, err := recordbudget.Saved(request.Budget, budgetNanos)
	if err != nil {
		return policy.ExecutionBudget{}, err
	}
	if err := validateModelEffort(request.Model, request.Effort); err != nil {
		return policy.ExecutionBudget{}, err
	}
	if err := reviewtarget.ValidateReviewTarget(request.ReviewTarget); err != nil {
		return policy.ExecutionBudget{}, err
	}
	return budget, nil
}
