package binding

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/groupfixture"
)

func TestPairReconciliationProvesTheMigratedHeadBeforeActing(t *testing.T) {
	groupfixture.RequireHeadProofBeforeTransition(t, 1, func(ctx context.Context, f controlfixture.ParentMigrationFixture, _ *pueue.Client) error {
		allowed, err := inspectionAllowsPairReconciliation(ctx, f.Store, f.Target)
		if err == nil && !allowed {
			t.Error("a proven head bound to the published pair did not allow reconciliation")
		}
		if err != nil && allowed {
			t.Error("reconciliation was allowed without a proven head")
		}
		return err
	})
}
