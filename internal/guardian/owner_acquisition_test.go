package guardian

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/ownerfixture"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
)

func TestGuardianRetainsPartialOwnerBeforeAcquisitionError(t *testing.T) {
	primary := errors.New("acquisition failed")
	release := errors.New("cleanup failed")
	owner := ownerfixture.New(&guardiantimeline.Timeline{}, release)
	g := &Guardian{options: guardiansetup.Options{AcquireOwner: func(context.Context) (guardiansetup.Owner, error) { return owner, primary }}}
	observed, err := g.acquireRunOwner(t.Context())
	if observed != owner || g.owner != owner {
		t.Fatal("partial owner discarded")
	}
	if !errors.Is(err, primary) || !errors.Is(err, release) {
		t.Fatalf("acquisition/cleanup cause lost: %v", err)
	}
	if owner.Releases() != 1 {
		t.Fatalf("cleanup attempts = %d", owner.Releases())
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
}
