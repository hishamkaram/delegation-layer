package groupfixture

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func RequireHeadProofBeforeTransition(t *testing.T, retryProofs int, act func(context.Context, controlfixture.ParentMigrationFixture, *pueue.Client) error) {
	t.Helper()
	f, client := UnpreparedMigrationFixture(t)
	err := pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		PublishVisibleGroupEdge(ctx, t, f)
		before := controlfixture.ParentMigrationTree(t, f.Store.Root)
		run := func() error { return act(ctx, f, client) }
		proofs, actErr := WithGroupEdgeProofBarriers(t, f.Store, true, run)
		if !errors.Is(actErr, prooferr.ErrUncertainDurability) || proofs != 1 {
			t.Fatalf("transition over an unproven head = %v with %d edge proofs, want uncertain durability from the one proof", actErr, proofs)
		}
		if !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
			t.Fatal("transition changed the root before its head was proven")
		}
		proofs, actErr = WithGroupEdgeProofBarriers(t, f.Store, false, run)
		if proofs != retryProofs {
			t.Fatalf("retry issued %d head proofs, want %d", proofs, retryProofs)
		}
		return actErr
	})
	if err != nil {
		t.Fatalf("retry after the barrier recovered: %v", err)
	}
}
