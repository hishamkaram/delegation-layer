package budgetctx

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// UnlimitedKey marks contexts issued by the execution owner. A plain
// unbounded context cannot authorize commands outside a supervised lifetime.
type UnlimitedKey struct{}

// deadlineContext exposes the timer owner's deadline. Done comes from a derived
// cancel context driven by that owner's single expiry observer.
type deadlineContext struct {
	context.Context
	deadline time.Time
}

func (c deadlineContext) Deadline() (time.Time, bool) { return c.deadline, !c.deadline.IsZero() }

func Deadline(budget policy.ExecutionBudget, started, enclosing time.Time) (time.Time, error) {
	if budget.Unlimited() {
		if !enclosing.IsZero() {
			return time.Time{}, taskfault.ErrIdentityMismatch
		}
		return time.Time{}, nil
	}
	duration, finite := budget.Finite()
	if !finite {
		return time.Time{}, taskfault.ErrIdentityMismatch
	}
	deadline := started.Add(duration)
	if enclosing.IsZero() {
		return deadline, nil
	}
	if enclosing.After(deadline) {
		return deadline, taskfault.ErrIdentityMismatch
	}
	return enclosing, nil
}

var ErrExpiredBeforeStart = errors.New("execution budget expired before provider start")

// Bind attaches the already selected wall limit and preserves cancellation
// by the budget owner's single expiry observer.
func Bind(parent context.Context, deadline time.Time) (context.Context, context.CancelFunc) {
	if deadline.IsZero() {
		parent = context.WithValue(parent, UnlimitedKey{}, true)
	}
	return context.WithCancel(deadlineContext{Context: parent, deadline: deadline})
}
