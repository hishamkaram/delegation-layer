package exchange_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchangefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

func TestUpgradeClientFailureErrorPreservesGraphAndIndependentCleanup(t *testing.T) {
	primary := errors.Join(context.DeadlineExceeded, errors.New("/private/socket primary"))
	cleanup := errors.New("/private/path cleanup")
	original := ownerframe.OwnerUpgradeReply{Protocol: ownerwire.UpgradeProtocol}
	for _, verified := range []bool{false, true} {
		reply, err := exchange.CompleteUpgrade(original, infraupgrade.UpgradeClientMutation, infraupgrade.UpgradeClientReplyRead, true, verified, primary, cleanup)
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, cleanup) {
			t.Fatal("lost original causes")
		}
		if (reply == original) != verified {
			t.Fatal("verified reply retention changed")
		}
		entries := exchangefixture.UpgradeFailures(err)
		if len(entries) != 2 || entries[0].Step != infraupgrade.UpgradeClientReplyRead || entries[1].Step != infraupgrade.UpgradeClientCleanup {
			t.Fatalf("independent edges lost: %+v", entries)
		}
		if entries[0].OutcomeUnknown == verified || entries[1].OutcomeUnknown == verified {
			t.Fatal("incorrect mutation uncertainty")
		}
		if entries[0].CauseCategory() != "deadline" || entries[1].CauseCategory() != "operational" {
			t.Fatal("cleanup inherited primary cause")
		}
		if strings.Contains(err.Error(), "private") {
			t.Fatal("raw error leaked")
		}
	}
}
