package stopfixture

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
)

type Observe func(context.Context, time.Time) error

func (f Observe) PrepareBudget(d time.Time) (expiry.BudgetRequest, error) {
	return func(ctx context.Context) error { return f(ctx, d) }, nil
}

type Prepare func(time.Time) (expiry.BudgetRequest, error)

func (f Prepare) PrepareBudget(d time.Time) (expiry.BudgetRequest, error) { return f(d) }
