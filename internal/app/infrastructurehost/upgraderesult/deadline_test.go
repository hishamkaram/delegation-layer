package upgraderesult_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgraderesult"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
)

// Only the supervisor's own marked maintenance-observation deadline is a
// verified timeout before the guarded transition; an unmarked deadline or a
// marked one joined to a fault stays a fault.
func TestUpgradeOutcomeMapsOnlyMarkedMaintenanceDeadlineToTimeout(t *testing.T) {
	marked := &supervisormaintenance.MaintenanceInterruptedError{Reason: supervisormaintenance.MaintenanceDeadlineReason, Cause: errors.Join(supervisormaintenance.ErrRuntimeQuiescenceBusy, context.DeadlineExceeded)}
	completed, err := upgraderesult.Project(upgradestate.PrivateUpgradeObservation{OperationID: upgradestate.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: upgradestate.UpgradeReactive, Phase: upgradestate.UpgradeMigrating, Completed: true}, marked)
	if completed.Condition != infraupgrade.UpgradeFault || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("post-completion interruption advised a repeat: condition=%s err=%v", completed.Condition, err)
	}
	for _, fixture := range []struct {
		name      string
		cause     error
		condition infraupgrade.UpgradeCondition
		reason    string
		fault     error
	}{
		{"marked deadline", marked, infraupgrade.UpgradeTimeout, supervisormaintenance.MaintenanceDeadlineReason, nil},
		{"marked cancellation", &supervisormaintenance.MaintenanceInterruptedError{Reason: supervisormaintenance.MaintenanceCanceledReason, Cause: context.Canceled}, infraupgrade.UpgradeTimeout, supervisormaintenance.MaintenanceCanceledReason, nil},
		{"marked under migration wrapper", errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, marked), infraupgrade.UpgradeTimeout, supervisormaintenance.MaintenanceDeadlineReason, nil},
		{"unmarked deadline", context.DeadlineExceeded, infraupgrade.UpgradeFault, "", context.DeadlineExceeded},
		{"marked with storage fault", errors.Join(marked, os.ErrPermission), infraupgrade.UpgradeFault, "", os.ErrPermission},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			outcome, err := upgraderesult.Project(upgradestate.PrivateUpgradeObservation{}, fixture.cause)
			if outcome.Condition != fixture.condition || outcome.ReasonCode != fixture.reason || fixture.fault == nil && err != nil || fixture.fault != nil && !errors.Is(err, fixture.fault) {
				t.Fatalf("condition=%s reason=%q err=%v", outcome.Condition, outcome.ReasonCode, err)
			}
		})
	}
}
