package upgraderesult_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgraderesult"

	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

func TestReadyCurrentUncompletedOperationRemainsTypedRefusal(t *testing.T) {
	// The control fence withholds a completed-A projection when A is still
	// pending. The resident must transport that refusal without a false report.
	outcome, err := upgraderesult.Project(upgradestate.PrivateUpgradeObservation{}, upgradestate.ErrPrivateUpgradeOperation)
	if err != nil || outcome.Condition != infraupgrade.UpgradeRefused || outcome.Report != (infraupgrade.UpgradeReport{}) || outcome.ReasonCode != "upgrade_operation_mismatch" {
		t.Fatalf("uncompleted A became invalid host evidence: %+v %v", outcome, err)
	}
}
