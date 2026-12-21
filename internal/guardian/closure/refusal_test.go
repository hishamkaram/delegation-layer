package closure

import (
	"context"
	"errors"
	"testing"

	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

type unprovenClosureRecords struct{ *closureTestRecords }

func (unprovenClosureRecords) LoadDurableLifetimeEvidenceContext(ctx context.Context, accept lifetimeread.LifetimeEvidenceAccept) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error) {
	return guardianrecordfixture.Unproven(ctx, accept)
}

func TestEvidenceWithoutProofIsRefusedBeforeAnyEffect(t *testing.T) {
	t.Run("closure proof", func(t *testing.T) {
		// The underlying records are closed, so only the missing proof can
		// refuse them.
		closed := newClosureTestRecords(t, lifetimerecord.LifetimeOwnerTask)
		if passive, err := ReadClosureProof(t.Context(), closed); err != nil || !passive.Closed() {
			t.Fatalf("fixture closure = closed %t, %v; want a closed closure", passive.Closed(), err)
		}
		durable, err := ReadDurableClosureProof(t.Context(), unprovenClosureRecords{closureTestRecords: closed})
		if !errors.Is(err, task.ErrInvalidPermit) {
			t.Fatalf("closure proof from unproven evidence = %v, want an invalid permit", err)
		}
		if _, proofErr := durable.Proof(); !errors.Is(proofErr, task.ErrInvalidPermit) {
			t.Fatalf("closure proof from unproven evidence is usable: %v", proofErr)
		}
	})
}

// The zero closure proof authorizes nothing.
func TestZeroDurableClosureProofIsRefused(t *testing.T) {
	proof, err := (DurableClosureProof{}).Proof()
	if !errors.Is(err, task.ErrInvalidPermit) || proof.Closed() {
		t.Fatalf("zero closure proof = closed %t, %v; want an invalid permit and no closure", proof.Closed(), err)
	}
}
