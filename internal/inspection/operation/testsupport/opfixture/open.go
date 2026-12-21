package opfixture

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type opener[T io.Closer] func(*taskdir.Store, taskspec.TaskRecord, contract.Binding, time.Time) (T, error)

// Open accepts the operation constructor so the same setup works inside and outside its package.
func Open[T io.Closer](t *testing.T, open opener[T], ownership string) (*taskdir.Store, T) {
	t.Helper()
	store, request, binding := New(t)
	binding.RunnerOwnership = ownership
	op, err := open(store, request, binding, time.Unix(100, 0))
	Must(t, err)
	t.Cleanup(func() { Must(t, op.Close()) })
	return store, op
}

// OpenOwned acquires the lifetime owner for the operation before returning.
func OpenOwned[T interface {
	io.Closer
	AcquireLifetimeOwner(context.Context) (*taskdir.LifetimeOwnerLease, error)
}](t *testing.T, open opener[T]) (*taskdir.Store, T) {
	t.Helper()
	store, request, binding := New(t)
	op, err := open(store, request, binding, time.Now().UTC())
	Must(t, err)
	t.Cleanup(func() { Must(t, op.Close()) })
	owner, err := op.AcquireLifetimeOwner(t.Context())
	OwnLifetime(t, owner)
	Must(t, err)
	return store, op
}

// OwnLifetime registers the fallback before the caller checks the acquisition
// error. Failure can still return a partially released lease. A caller may
// release it sooner when the next observation requires a free owner.
func OwnLifetime(t *testing.T, owner *taskdir.LifetimeOwnerLease) {
	t.Helper()
	t.Cleanup(func() {
		if owner.CleanupPending() {
			Must(t, owner.Release())
		}
	})
}
