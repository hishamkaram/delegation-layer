// Package pidvacancy proves that no live process occupies a started worker's
// PID when neither an initial identity nor a reaped child status is available.
package pidvacancy

import (
	"context"
	"math"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopepoll"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// Wait never adopts a new identity or signals the occupant. Even a reused
// live PID keeps custody pending. A lookup failure must be retried by the owner.
func Wait(ctx context.Context, pid int) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if pid <= 1 || pid > math.MaxInt32 {
		return scopeerr.ErrInvalidLaunchRef
	}
	return scopepoll.UntilEmpty(ctx, scopepoll.Interval, func() (bool, error) {
		return probe(pid)
	}, scopepoll.Sleep)
}
