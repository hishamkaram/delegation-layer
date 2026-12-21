package servicefault

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

var (
	ErrManager           = errors.New("gateway service manager operation failed")
	ErrPending           = errors.New("gateway connector stop remains unconfirmed")
	ErrGUIRequired       = errors.New("gateway LaunchAgent requires this user's available GUI launchd domain")
	ErrServiceChanged    = errors.New("gateway service definition changed during reconciliation; retry")
	ErrManagerCacheStale = errors.New("gateway service manager cache is stale; run service stop on this profile, then retry")
)

// IsPending reports an unconfirmed stop with no independent fault. A concrete
// observation, identity, configuration or cleanup failure remains a fault even
// when the stop also carries ErrPending.
func IsPending(err error) bool {
	return errors.Is(err, ErrPending) && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, ErrPending) || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded)
	})
}
