package upgraderesult

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/cleanupclaim"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Project(observed upgradestate.PrivateUpgradeObservation, cause error) (infraupgrade.UpgradeOutcome, error) {
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}}
	if observed.OperationID != "" {
		phase := infraupgrade.UpgradePhase(observed.Phase)
		if observed.Phase == upgradestate.UpgradeAbandoning {
			phase = infraupgrade.UpgradeDraining
		}
		outcome.Report = infraupgrade.UpgradeReport{
			OperationID: infraupgrade.UpgradeOperationID(observed.OperationID), Mode: infraupgrade.UpgradeMode(observed.Mode), Phase: phase, Predecessor: observed.Predecessor, Completed: observed.Completed, Abandoned: observed.Abandoned,
		}
	}
	var progress *upgradestate.PrivateUpgradeError
	if errors.As(cause, &progress) {
		outcome.ReasonCode = progress.ReasonCode
	}
	if cause == nil {
		return outcome, outcome.Validate()
	}
	if cleanupclaim.Retained(cause) {
		outcome.Condition = infraupgrade.UpgradeFault
		return outcome, errors.Join(cause, outcome.Validate())
	}
	if supervisormaintenance.MaintenanceBusy(cause) || pureUpgradePending(cause) || pureDaemonWaitPending(cause) {
		outcome.Condition = infraupgrade.UpgradePending
		return outcome, outcome.Validate()
	}
	// Only a marked maintenance observation before completion is a handled
	// timeout: repeating the same request resumes that observation from its
	// recorded closures. After completion, a repeated request takes the
	// completed-history path and would not resume post-completion inspection
	// work, so that interruption remains a fault, as does any other deadline,
	// including one around a daemon Start.
	if reason, interrupted := supervisormaintenance.MaintenanceObservationInterrupted(cause); interrupted && !observed.Completed {
		outcome.Condition = infraupgrade.UpgradeTimeout
		outcome.ReasonCode = reason
		return outcome, outcome.Validate()
	}
	if prooferr.AllErrorCauses(cause, func(err error) bool {
		return errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) || errors.Is(err, upgradestate.ErrPrivateUpgradeNotRetained)
	}) {
		outcome.Condition = infraupgrade.UpgradeRefused
		outcome.ReasonCode = "upgrade_operation_mismatch"
		return outcome, outcome.Validate()
	}
	outcome.Condition = infraupgrade.UpgradeFault
	return outcome, errors.Join(cause, outcome.Validate())
}

func pureUpgradePending(cause error) bool {
	return prooferr.DecisionIs(cause, upgradestate.ErrPrivateUpgradePending) && !taskdir.CleanupFault(cause) && prooferr.AllErrorCauses(cause, func(err error) bool {
		return errors.Is(err, upgradestate.ErrPrivateUpgradePending) || errors.Is(err, queueprotocol.ErrUnknown)
	})
}

// Infrastructure alone marks a validated live historical custodian or an
// actual outstanding current Wait. Neither marker grants closure or Start.
type historicalDaemonWaitPending interface {
	HistoricalDaemonWaitPending()
}

type rootDaemonWaitQuiescencePending interface {
	RootDaemonWaitQuiescencePending()
}

func pureDaemonWaitPending(cause error) bool {
	return !taskdir.CleanupFault(cause) && daemonWaitPendingBranch(cause)
}

func daemonWaitPendingBranch(cause error) bool {
	if cause == nil {
		return false
	}
	if _, marked := cause.(historicalDaemonWaitPending); marked {
		return singleOwnerPendingCause(errors.Unwrap(cause))
	}
	if _, marked := cause.(rootDaemonWaitQuiescencePending); marked {
		return singleOwnerPendingCause(errors.Unwrap(cause))
	}
	if joined, ok := cause.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			// Each independent branch needs its own origin. An untagged
			// pending or migration-required fault cannot borrow a sibling tag.
			if !daemonWaitPendingBranch(child) {
				return false
			}
		}
		return true
	}
	return daemonWaitPendingBranch(errors.Unwrap(cause))
}

func singleOwnerPendingCause(cause error) bool {
	if cause == nil {
		return false
	}
	// The origin wraps one cause. A marked joined graph could otherwise lend
	// the tag to an independent, untagged branch with the same sentinel leaf.
	if _, joined := cause.(interface{ Unwrap() []error }); joined {
		return false
	}
	if child := errors.Unwrap(cause); child != nil {
		return singleOwnerPendingCause(child)
	}
	return errors.Is(cause, infraprotocol.ErrOwnerPending)
}
