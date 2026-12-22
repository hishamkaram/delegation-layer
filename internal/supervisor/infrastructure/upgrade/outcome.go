package upgrade

import (
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func ValidateUpgradeHostOutcome(outcome UpgradeOutcome, preflight UpgradePreflight, request UpgradeRequest) error {
	if outcome == (UpgradeOutcome{}) || outcome.Preflight != preflight {
		return infraorigin.ErrIdentity
	}
	return ValidateUpgradeOutcomeSubject(request, outcome)
}

func ValidateUpgradeOutcomeSubject(request UpgradeRequest, outcome UpgradeOutcome) error {
	if err := outcome.Validate(); err != nil {
		return err
	}
	if request.OperationID != "" && outcome.Report != (UpgradeReport{}) && request.OperationID != outcome.Report.OperationID {
		return infraorigin.ErrIdentity
	}
	if request.Action == UpgradeReadyCurrent && !readyCurrentReportValid(outcome) {
		return infraorigin.ErrIdentity
	}
	if outcome.Disposition.Kind == infradisposition.DispositionStarted && outcome.Disposition.Context != request.Context {
		return infraorigin.ErrIdentity
	}
	return validateAction(request, outcome)
}

func validateAction(request UpgradeRequest, outcome UpgradeOutcome) error {
	if outcome.Report.Abandoned && request.Action != UpgradeAbandon {
		return infraorigin.ErrIdentity
	}
	if request.Action.Coordination() && outcome.Condition == UpgradeOK {
		if outcome.Report.Phase != UpgradeDraining || outcome.Report.Mode != UpgradeOperationRequired ||
			(request.Action == UpgradeAbandon) != outcome.Report.Abandoned {
			return infraorigin.ErrIdentity
		}
	}
	if !request.Action.Passive() && outcome.Condition == UpgradeOK && outcome.Report == (UpgradeReport{}) && outcome.Disposition == (infradisposition.Disposition{}) {
		return infraorigin.ErrIdentity
	}
	return nil
}

func readyCurrentReportValid(outcome UpgradeOutcome) bool {
	if outcome.Report == (UpgradeReport{}) {
		return outcome.Condition != UpgradeOK
	}
	return outcome.Report.Completed
}
