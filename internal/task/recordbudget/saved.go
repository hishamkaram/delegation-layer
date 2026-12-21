package recordbudget

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
)

// Saved requires canonical budget text and its derived
// nanosecond projection, as written by NormalizeRequestedConfig.
func Saved(text string, nanos int64) (policy.ExecutionBudget, error) {
	budget, err := policy.ParseExecutionBudget(text)
	if err != nil {
		return policy.ExecutionBudget{}, err
	}
	if text != budget.String() || nanos != budget.Nanos() {
		return policy.ExecutionBudget{}, errors.New("requested budget must be normalized and match budget_nanos")
	}
	return budget, nil
}
