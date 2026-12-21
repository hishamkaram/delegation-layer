package taskdir

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestJoinedLifetimeCleanupDoesNotRetryLaterMatchingLease(t *testing.T) {
	fixture, acquire, held := partialLifetimeSubject(t, "control")
	testassert.Must(t, held.Release())
	lease, err := acquire(t.Context(), true)
	testassert.Must(t, err)
	fault := &partialOwnerFault{maintenance: true, cause: task.ErrLockBusy}
	fixture.Primary().SetFaultInjector(fault)
	t.Cleanup(func() {
		fault.maintenance = false
		if closeErr := lease.Release(); closeErr != nil {
			fixture.Retain()
			t.Error(closeErr)
		}
	})
	pending := lease.ReleaseWithError(errors.New("pending work"))
	priorFixture, priorAcquire, priorHeld := partialLifetimeSubject(t, "control")
	testassert.Must(t, priorHeld.Release())
	priorLease, err := priorAcquire(t.Context(), true)
	testassert.Must(t, err)
	priorFixture.Primary().SetFaultInjector(fault)
	historical := priorLease.ReleaseWithError(errors.New("historical work"))
	fault.maintenance = false
	testassert.Must(t, priorLease.Release())
	joined := errors.Join(historical, fmt.Errorf("nested: %w", pending))
	if got := lease.ReleaseWithError(joined); reflect.TypeOf(got) != reflect.TypeOf(joined) || !errors.Is(got, joined) || !lease.CleanupPending() {
		t.Fatal("later matching cleanup lease was implicitly retried")
	}
	testassert.Must(t, lease.Release())
	if got := lease.ReleaseWithError(joined); !errors.Is(got, joined) || !errors.Is(got, task.ErrLockBusy) {
		t.Fatal("explicit settlement erased historical typed failure")
	}
}
