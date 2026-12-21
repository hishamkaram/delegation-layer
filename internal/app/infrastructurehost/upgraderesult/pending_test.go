package upgraderesult_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/waitmarker"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/retainedfault"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgraderesult"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type settledUpgradeCleanupError struct{ cause error }

func (e *settledUpgradeCleanupError) Error() string                 { return "settled cleanup fault" }
func (e *settledUpgradeCleanupError) Unwrap() error                 { return e.cause }
func (e *settledUpgradeCleanupError) RetainedStore() *taskdir.Store { return nil }

type rootWaitPendingTestError struct{ cause error }

func (e *rootWaitPendingTestError) Error() string                  { return "current Wait fixture pending" }
func (e *rootWaitPendingTestError) Unwrap() error                  { return e.cause }
func (*rootWaitPendingTestError) RootDaemonWaitQuiescencePending() {}

func canonicalUpgradeWaitError(cause error) error {
	return fmt.Errorf("advance authorized upgrade generation: %w", fmt.Errorf("%w: wait for dispatched predecessor shutdown: %w", queueprotocol.ErrPrivateSupervisorMigrationRequired, cause))
}

func TestUpgradeWaitPendingClassificationPreservesIndependentFaults(t *testing.T) {
	privatePending := &upgradestate.PrivateUpgradeError{ReasonCode: "predecessor_wait_pending", Err: upgradestate.ErrPrivateUpgradePending}
	privateUnknown := &upgradestate.PrivateUpgradeError{ReasonCode: "successor_birth_unknown", Err: errors.Join(upgradestate.ErrPrivateUpgradePending, queueprotocol.ErrUnknown)}
	tagged := &waitmarker.HistoricalError{Cause: infraprotocol.ErrOwnerPending}
	current := &rootWaitPendingTestError{cause: infraprotocol.ErrOwnerPending}
	for _, test := range []struct {
		name      string
		cause     error
		condition infraupgrade.UpgradeCondition
		retained  error
	}{
		{"unbranded owner pending", infraprotocol.ErrOwnerPending, infraupgrade.UpgradeFault, infraprotocol.ErrOwnerPending},
		{"unbranded owner pending through migration", canonicalUpgradeWaitError(infraprotocol.ErrOwnerPending), infraupgrade.UpgradeFault, infraprotocol.ErrOwnerPending},
		{"private wait pending", privatePending, infraupgrade.UpgradePending, nil},
		{"private wait plus required context", canonicalUpgradeWaitError(privatePending), infraupgrade.UpgradeFault, queueprotocol.ErrPrivateSupervisorMigrationRequired},
		{"private unknown birth", privateUnknown, infraupgrade.UpgradePending, nil},
		{"private unknown birth plus required context", canonicalUpgradeWaitError(privateUnknown), infraupgrade.UpgradeFault, queueprotocol.ErrPrivateSupervisorMigrationRequired},
		{"independent required plus private pending", errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, privatePending), infraupgrade.UpgradeFault, queueprotocol.ErrPrivateSupervisorMigrationRequired},
		{"tagged historical custodian", tagged, infraupgrade.UpgradePending, nil},
		{"cold predecessor current Wait", &upgradestate.PrivateUpgradeError{ReasonCode: "predecessor_custody_unavailable", Err: current}, infraupgrade.UpgradePending, nil},
		{"cold predecessor historical Wait", &upgradestate.PrivateUpgradeError{ReasonCode: "predecessor_custody_unavailable", Err: tagged}, infraupgrade.UpgradePending, nil},
		{"current plus historical Wait", errors.Join(current, tagged), infraupgrade.UpgradePending, nil},
		{"cold current plus untagged owner", errors.Join(current, infraprotocol.ErrOwnerPending), infraupgrade.UpgradeFault, infraprotocol.ErrOwnerPending},
		{"cold current plus untagged upgrade", errors.Join(current, upgradestate.ErrPrivateUpgradePending), infraupgrade.UpgradeFault, upgradestate.ErrPrivateUpgradePending},
		{"cold current plus storage", errors.Join(current, os.ErrPermission), infraupgrade.UpgradeFault, os.ErrPermission},
		{"cold current tag contains joined cause", &rootWaitPendingTestError{cause: errors.Join(infraprotocol.ErrOwnerPending, os.ErrPermission)}, infraupgrade.UpgradeFault, os.ErrPermission},
		{"wrapped tagged historical custodian", fmt.Errorf("advance authorized upgrade generation: %w", tagged), infraupgrade.UpgradePending, nil},
		{"multiple tagged historians", errors.Join(tagged, &waitmarker.HistoricalError{Cause: infraprotocol.ErrOwnerPending}), infraupgrade.UpgradePending, nil},
		{"tagged plus untagged owner", errors.Join(tagged, infraprotocol.ErrOwnerPending), infraupgrade.UpgradeFault, infraprotocol.ErrOwnerPending},
		{"tagged plus independent required", errors.Join(tagged, queueprotocol.ErrPrivateSupervisorMigrationRequired), infraupgrade.UpgradeFault, queueprotocol.ErrPrivateSupervisorMigrationRequired},
		{"tagged plus unknown", errors.Join(tagged, queueprotocol.ErrUnknown), infraupgrade.UpgradeFault, queueprotocol.ErrUnknown},
		{"tagged plus storage", errors.Join(tagged, os.ErrPermission), infraupgrade.UpgradeFault, os.ErrPermission},
		{"tagged plus native uncertainty", errors.Join(tagged, scopeerr.ErrUnverifiableLaunch), infraupgrade.UpgradeFault, scopeerr.ErrUnverifiableLaunch},
		{"tagged plus evidence fault", errors.Join(tagged, task.ErrEvidenceFault), infraupgrade.UpgradeFault, task.ErrEvidenceFault},
		{"tagged plus cancellation", errors.Join(tagged, context.Canceled), infraupgrade.UpgradeFault, context.Canceled},
		{"tagged plus deadline", errors.Join(tagged, context.DeadlineExceeded), infraupgrade.UpgradeFault, context.DeadlineExceeded},
		{"tagged retains cleanup", &retainedfault.Error{Cause: tagged}, infraupgrade.UpgradeFault, infraprotocol.ErrOwnerPending},
		{"tagged settled cleanup fault", &settledUpgradeCleanupError{cause: tagged}, infraupgrade.UpgradeFault, infraprotocol.ErrOwnerPending},
		{"tagged scope contains independent storage", &waitmarker.HistoricalError{Cause: errors.Join(infraprotocol.ErrOwnerPending, os.ErrPermission)}, infraupgrade.UpgradeFault, os.ErrPermission},
		{"tagged scope contains untagged branch", &waitmarker.HistoricalError{Cause: errors.Join(tagged, infraprotocol.ErrOwnerPending)}, infraupgrade.UpgradeFault, infraprotocol.ErrOwnerPending},
		{"bare migration required", queueprotocol.ErrPrivateSupervisorMigrationRequired, infraupgrade.UpgradeFault, queueprotocol.ErrPrivateSupervisorMigrationRequired},
		{"owner plus unknown", errors.Join(infraprotocol.ErrOwnerPending, queueprotocol.ErrUnknown), infraupgrade.UpgradeFault, queueprotocol.ErrUnknown},
		{"owner plus native uncertainty", canonicalUpgradeWaitError(errors.Join(infraprotocol.ErrOwnerPending, scopeerr.ErrUnverifiableLaunch)), infraupgrade.UpgradeFault, scopeerr.ErrUnverifiableLaunch},
		{"owner plus evidence fault", canonicalUpgradeWaitError(errors.Join(infraprotocol.ErrOwnerPending, task.ErrEvidenceFault)), infraupgrade.UpgradeFault, task.ErrEvidenceFault},
		{"owner plus storage fault", canonicalUpgradeWaitError(errors.Join(infraprotocol.ErrOwnerPending, os.ErrPermission)), infraupgrade.UpgradeFault, os.ErrPermission},
		{"owner plus cancellation", canonicalUpgradeWaitError(errors.Join(infraprotocol.ErrOwnerPending, context.Canceled)), infraupgrade.UpgradeFault, context.Canceled},
		{"owner plus deadline", canonicalUpgradeWaitError(errors.Join(infraprotocol.ErrOwnerPending, context.DeadlineExceeded)), infraupgrade.UpgradeFault, context.DeadlineExceeded},
		{"owner retained cleanup", &retainedfault.Error{Cause: infraprotocol.ErrOwnerPending}, infraupgrade.UpgradeFault, infraprotocol.ErrOwnerPending},
		{"owner settled cleanup fault", &settledUpgradeCleanupError{cause: infraprotocol.ErrOwnerPending}, infraupgrade.UpgradeFault, infraprotocol.ErrOwnerPending},
		{"private pending plus cancellation", canonicalUpgradeWaitError(errors.Join(privatePending, context.Canceled)), infraupgrade.UpgradeFault, context.Canceled},
		{"private pending plus native fault", canonicalUpgradeWaitError(errors.Join(privatePending, scopeerr.ErrUnverifiableLaunch)), infraupgrade.UpgradeFault, scopeerr.ErrUnverifiableLaunch},
		{"private pending plus storage fault", canonicalUpgradeWaitError(errors.Join(privatePending, os.ErrPermission)), infraupgrade.UpgradeFault, os.ErrPermission},
	} {
		t.Run(test.name, func(t *testing.T) {
			outcome, err := upgraderesult.Project(upgradestate.PrivateUpgradeObservation{}, test.cause)
			if outcome.Condition != test.condition || test.retained == nil && err != nil || test.retained != nil && !errors.Is(err, test.retained) {
				t.Fatalf("Wait pending classification: condition=%s want=%s err=%v", outcome.Condition, test.condition, err)
			}
		})
	}
}
