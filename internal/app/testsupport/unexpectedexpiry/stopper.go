package unexpectedexpiry

import (
	"context"
	"errors"
	"time"

	execexpiry "github.com/hishamkaram/delegation-layer/internal/execution/expiry"
)

// Stopper refuses expiry in scenarios with self-terminating commands.
type Stopper struct{}

func (Stopper) PrepareBudget(time.Time) (execexpiry.BudgetRequest, error) {
	return func(context.Context) error { return errors.New("unexpected signal test budget expiry") }, nil
}
