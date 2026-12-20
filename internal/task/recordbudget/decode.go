package recordbudget

import (
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// Decode decodes the provider.start and stop-request budget
// representation: a positive budget_nanos, or the unlimited marker with
// budget_nanos zero.
func Decode(nanos int64, unlimited bool) (policy.ExecutionBudget, error) {
	if unlimited {
		if nanos != 0 {
			return policy.ExecutionBudget{}, fmt.Errorf("%w: unlimited budget has nonzero budget_nanos", recordfault.ErrIdentityMismatch)
		}
		return policy.UnlimitedExecutionBudget(), nil
	}
	if nanos <= 0 {
		return policy.ExecutionBudget{}, errors.New("budget_nanos must be positive for a finite budget")
	}
	return policy.FiniteExecutionBudget(time.Duration(nanos))
}
