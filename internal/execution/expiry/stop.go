package expiry

import (
	"context"
	"time"
)

// Stopper durably prepares one budget request while expiry owns the completion
// barrier. Preparation performs no supervisor commands. The returned operation
// must release its resources even when its observation context is already done.
// Context must never cancel an external process; in-flight clients retain Wait.
type Stopper interface {
	PrepareBudget(time.Time) (BudgetRequest, error)
}

// CauseStopper durably prepares an expiry with its explicit reason.
// Historical finite helpers need only Stopper; provider silence requires this port.
type CauseStopper interface {
	PrepareStop(time.Time, string) (BudgetRequest, error)
}

// BudgetRequest observes a prepared stop through the bound supervisor.
type BudgetRequest func(context.Context) error
