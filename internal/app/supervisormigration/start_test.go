package supervisormigration_test

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerrefresh"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisormigration"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
)

func TestSupervisorMigrationPreservesAcceptedStartReviewReason(t *testing.T) {
	for _, reason := range []string{ownerrefresh.SuccessorStartAccepted, "successor_birth_unknown"} {
		t.Run(reason, func(t *testing.T) {
			cause := &upgradestate.PrivateUpgradeError{ReasonCode: reason, Err: upgradestate.ErrPrivateUpgradePending}
			result := commandcapture.Of(supervisormigration.Failure(supervisorview.New("migrate"), errors.Join(cause, os.ErrPermission)))
			control := result.Response.SupervisorControl
			if result.Code != 1 || control.ReasonCode != reason || control.NextAction != "stop_and_report" || control.FirstBlocker == nil || control.FirstBlocker.Kind != "upgrade" || control.FirstBlocker.ReasonCode != reason || control.FirstBlocker.NextAction != "stop_and_report" || !errors.Is(result.Err, upgradestate.ErrPrivateUpgradePending) || !errors.Is(result.Err, os.ErrPermission) {
				t.Fatalf("migration lost review disposition or a concrete fault: code=%d control=%+v err=%v", result.Code, control, result.Err)
			}
		})
	}
	privateReason := "private-unrecognized-reason-canary"
	result := commandcapture.Of(supervisormigration.Failure(supervisorview.New("migrate"), &upgradestate.PrivateUpgradeError{ReasonCode: privateReason, Err: upgradestate.ErrPrivateUpgradePending}))
	if result.Response.SupervisorControl.ReasonCode == privateReason || result.Response.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatal("unrecognized private metadata became public upgrade guidance")
	}
}
