package recovery

import (
	"context"
)

// OwnedContext bounds reconciliation independently of the failed owner's
// request while its caller retains the existing lease.
func OwnedContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), lifetimeRecoveryTimeout)
}
