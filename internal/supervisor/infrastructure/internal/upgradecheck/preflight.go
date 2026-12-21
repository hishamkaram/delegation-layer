package upgradecheck

import (
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

// Explicit classifies a dedicated preflight independently of legacy preparation.
func Explicit(err error) infraupgrade.UpgradePreflight {
	if err != nil {
		return infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightFailed, ReasonCode: "upgrade_preflight_failed"}
	}
	return infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}
}

// Initial requires a complete, validated result from the original preparation.
func Initial(o infrapreparation.PreparationOutcome, err error) infraupgrade.UpgradePreflight {
	if err == nil && o != (infrapreparation.PreparationOutcome{}) && o.Condition == infradisposition.PreparationOK && o.Validate() == nil &&
		(o.Disposition != (infradisposition.Disposition{}) || o.Report != (infrapreparation.ManualMigrationReport{}) || o.RuntimeRestart != (infrarestart.RuntimeRestartReport{})) {
		return infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}
	}
	return infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightFailed, ReasonCode: "initial_preparation_failed"}
}

// Outcome applies the preflight result before the host capability is queried.
func Outcome(preflight infraupgrade.UpgradePreflight) infraupgrade.UpgradeOutcome {
	outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: preflight}
	switch preflight.State {
	case infraupgrade.UpgradePreflightPending:
		outcome.Condition = infraupgrade.UpgradePending
	case infraupgrade.UpgradePreflightFailed:
		outcome.Condition, outcome.ReasonCode = infraupgrade.UpgradeRefused, preflight.ReasonCode
	case infraupgrade.UpgradePreflightPassed:
	}
	return outcome
}
