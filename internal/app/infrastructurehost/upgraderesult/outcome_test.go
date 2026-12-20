package upgraderesult_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/retainedfault"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgraderesult"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

func TestUpgradeOutcomeDoesNotHideIndependentOrPostMutationFault(t *testing.T) {
	for _, fixture := range []struct {
		name      string
		cause     error
		condition infraupgrade.UpgradeCondition
		fault     error
	}{
		{"handled pending", &upgradestate.PrivateUpgradeError{ReasonCode: "predecessor_wait_pending", Err: upgradestate.ErrPrivateUpgradePending}, infraupgrade.UpgradePending, nil},
		{"dispatched endpoint handoff", &upgradestate.PrivateUpgradeError{ReasonCode: "handoff_in_progress", Err: errors.Join(upgradestate.ErrPrivateUpgradePending, queueprotocol.ErrUnknown)}, infraupgrade.UpgradePending, nil},
		{"handoff with independent missing file", errors.Join(&upgradestate.PrivateUpgradeError{ReasonCode: "handoff_in_progress", Err: errors.Join(upgradestate.ErrPrivateUpgradePending, queueprotocol.ErrUnknown)}, os.ErrNotExist), infraupgrade.UpgradeFault, os.ErrNotExist},
		{"pending with storage fault", errors.Join(upgradestate.ErrPrivateUpgradePending, os.ErrPermission), infraupgrade.UpgradeFault, os.ErrPermission},
		{"pending with retained owner", &retainedfault.Error{Cause: upgradestate.ErrPrivateUpgradePending}, infraupgrade.UpgradeFault, upgradestate.ErrPrivateUpgradePending},
		{"pending after cancelled barrier", errors.Join(upgradestate.ErrPrivateUpgradePending, context.Canceled), infraupgrade.UpgradeFault, context.Canceled},
		{"pending after deadline barrier", errors.Join(upgradestate.ErrPrivateUpgradePending, context.DeadlineExceeded), infraupgrade.UpgradeFault, context.DeadlineExceeded},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			outcome, err := upgraderesult.Project(upgradestate.PrivateUpgradeObservation{}, fixture.cause)
			if outcome.Condition != fixture.condition || fixture.fault == nil && err != nil || fixture.fault != nil && !errors.Is(err, fixture.fault) {
				t.Fatalf("condition=%s err=%v", outcome.Condition, err)
			}
		})
	}
}

func TestUpgradeContactPendingKeepsTransportAndCleanupFaults(t *testing.T) {
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradePending, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPending}}
	for _, fixture := range []struct {
		cause   error
		handled bool
	}{
		{infraprotocol.ErrOwnerPending, true},
		{errors.Join(infraprotocol.ErrOwnerPending, os.ErrPermission), false},
		{errors.Join(infraprotocol.ErrOwnerPending, context.DeadlineExceeded), false},
		{&retainedfault.Error{Cause: infraprotocol.ErrOwnerPending}, false},
	} {
		observed, err := upgraderesult.NormalizeContact(outcome, fixture.cause)
		if observed != outcome || fixture.handled && err != nil || !fixture.handled && !errors.Is(err, fixture.cause) {
			t.Fatalf("pending normalized independent fault: outcome=%+v err=%v", observed, err)
		}
	}
}
