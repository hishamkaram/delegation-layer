package group

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorcontinuation "github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/groupfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A continuation is submitted to the supervisor that successor revalidation
// returns. When the inspection head was reached through a visible migration
// edge whose target journal does not exist yet, the edge is proven before any
// supervisor is returned: a failed barrier is uncertain durability with no
// supervisor, and a retry repeats the proof and returns the migrated head.
func TestContinuationSuccessorProvesTheMigratedHeadItFollows(t *testing.T) {
	f, _ := groupfixture.UnpreparedMigrationFixture(t)
	barriers := groupfixture.NewGroupEdgeProofBarriers(f.Store.Root, true)
	// Revalidation opens and closes its own store, so the proof barrier is
	// observed on that store.
	open := func(ctx context.Context, root string) (*taskdir.Store, error) {
		store, err := openRecoveryMetadataStore(ctx, root)
		if err == nil {
			store.SetFaultInjector(barriers)
		}
		return store, err
	}
	err := pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		groupfixture.PublishVisibleGroupEdge(ctx, t, f)

		ready, validateErr := supervisorcontinuation.RevalidateContinuationSuccessor(ctx, f.Store.Root, f.Target, open)
		if !errors.Is(validateErr, prooferr.ErrUncertainDurability) || barriers.Hits() != 1 {
			t.Fatalf("revalidation over an unproven head = %v with %d edge proofs, want uncertain durability from the one proof", validateErr, barriers.Hits())
		}
		if ready != (supervisorref.SupervisorRef{}) {
			t.Fatalf("revalidation returned supervisor %+v without a proven head", ready)
		}

		barriers = groupfixture.NewGroupEdgeProofBarriers(f.Store.Root, false)
		ready, validateErr = supervisorcontinuation.RevalidateContinuationSuccessor(ctx, f.Store.Root, f.Target, open)
		if validateErr != nil || barriers.Hits() != 1 {
			t.Fatalf("revalidation retry = %v with %d edge proofs, want the repeated proof", validateErr, barriers.Hits())
		}
		if ready != f.Target {
			t.Fatalf("revalidation retry returned %+v, want the migrated head's supervisor", ready)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
