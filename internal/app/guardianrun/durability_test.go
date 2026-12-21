package guardianrun_test

import (
	"errors"
	"testing"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/custody"
	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Custody is released only on a durable closure: a closure whose records a
// crash could still remove keeps the views, and the release retries later.
func TestLifetimeCustodyReleaseAcknowledgesClosureFirst(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	registration := custodyfixture.RecordLifetime(t, td, custodyfixture.NewPlacement(t), lifetimerecord.LifetimeTerminationCompleted)
	custodyfixture.BindView(t, registration)

	store.SetFaultInjector(&lifetimeDirectoryBarrierFault{failAt: 1})
	err := custody.Release(t.Context(), td, nil)
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("release over an unacknowledged closure = %v, want uncertain durability", err)
	}
	if !custodyfixture.Pending(t, registration) {
		t.Fatal("custody was released before its closure was durable")
	}
	if err = custody.Release(t.Context(), td, nil); err != nil {
		t.Fatal(err)
	}
	if custodyfixture.Pending(t, registration) {
		t.Fatal("custody was not released over a durable closure")
	}
}
