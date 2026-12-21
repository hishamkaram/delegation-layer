package binding

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/taskfixture"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestSavedClientCancellationPrecedesExecutableSelection(t *testing.T) {
	fixture := taskfixture.NewHelperAdmissionFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	invalid := supervisorref.SupervisorRef{ConfigPath: supervisorroot.ConfigPath(fixture.Store.Root)}
	client, err := RecoverPrivateClient(ctx, fixture.Store, invalid, pueue.Options{}, installation.ExecutableLookup{})
	if client != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled saved client selected invalid executable data: %v", err)
	}
	client, err = NewControlClient(ctx, fixture.Store.Root, invalid, pueue.Options{}, installation.ExecutableLookup{})
	if client != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled control client selected invalid executable data: %v", err)
	}
}

func TestPairReconciliationRejectsRootReplacedBeforeBootstrapLock(t *testing.T) {
	fixture := taskfixture.NewHelperAdmissionFixture(t)
	if _, err := fixture.Store.PinRootContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Simulate replacement after the resident pinned its Store but before it
	// acquired the pathname-based bootstrap lock. Both Stores remain owned.
	if err := os.Rename(fixture.Store.Root, fixture.Store.Root+"-original"); err != nil {
		t.Fatal(err)
	}
	replacement, err := taskdir.InitStore(fixture.Store.Root)
	if err != nil {
		t.Fatal(err)
	}
	fixture.OtherStores = append(fixture.OtherStores, replacement)
	err = pueue.WithBootstrapLockContext(t.Context(), fixture.Store.Root, func(ctx context.Context) error {
		return ReconcilePublishedSupervisorWithLock(ctx, fixture.Store, pueue.Options{}, installation.ExecutableLookup{}, false)
	})
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("reconciliation accepted a different root after waiting for its lock: %v", err)
	}
}
