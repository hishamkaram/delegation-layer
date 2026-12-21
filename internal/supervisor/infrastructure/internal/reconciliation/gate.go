package reconciliation

import (
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	residentcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/retained"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// Gate remembers only the restart selected by a validated runtime observation.
// The resident server owns synchronization with admission and permanent stop.
// This zero value starts inactive. The control journal owns durable progress.
type Gate struct{ from infrastartup.StartupReference }

func (g *Gate) Active() bool { return g.from != (infrastartup.StartupReference{}) }

// Allows preserves control probes and reconciliation for the same predecessor.
func (g *Gate) Allows(request ownerframe.OwnerRequest) bool {
	return !g.Active() || request.Action == ownerframe.OwnerStatus || request.Action == ownerframe.OwnerRuntimeRestartPreflight ||
		(request.Action == ownerframe.OwnerRuntimeRestart && request.RestartFrom == g.from)
}

// Safe classifies the host result before admission is locked. Retained cleanup
// and independent faults cannot grant same-predecessor retry.
func Safe(failure infrapreparation.PreparationFailure, cause error, condition infradisposition.PreparationCondition) bool {
	return observationFailure(failure) && !residentcleanup.Retains(cause) && condition != infradisposition.PreparationFault
}

// Observe returns true if this result requires closing admission. The immutable
// purpose is consulted only in the absence of a usable progress report.
func (g *Gate) Observe(from infrastartup.StartupReference, outcome infrapreparation.PreparationOutcome, safe bool, purpose func() infrastartup.InitialOperation) (stop bool) {
	if !safe {
		return g.Active() || outcome.RuntimeRestart != (infrarestart.RuntimeRestartReport{}) || matchesPurpose(from, purpose())
	}
	if outcome.RuntimeRestart == (infrarestart.RuntimeRestartReport{}) && !pendingPurpose(from, outcome.Condition, purpose) {
		return false
	}
	if !matchesFrom(from, outcome.RuntimeRestart, g.from) {
		return true
	}
	if outcome.RuntimeRestart.Phase == infrarestart.RuntimeRestartReady {
		g.from = infrastartup.StartupReference{}
	} else {
		g.from = from
	}
	return false
}

// A safe replacement pending reply may omit the report while the control
// journal still names the failed resident. Its immutable purpose keeps
// same-From RPCs callable without inventing a phase or ownership.
func matchesPurpose(from infrastartup.StartupReference, initial infrastartup.InitialOperation) bool {
	return initial.Kind == infrastartup.InitialRuntimeRestart && initial.RestartFrom == from && from != (infrastartup.StartupReference{})
}

func pendingPurpose(from infrastartup.StartupReference, condition infradisposition.PreparationCondition, purpose func() infrastartup.InitialOperation) bool {
	return (condition == infradisposition.PreparationPending || condition == infradisposition.PreparationBusy || condition == infradisposition.PreparationTimeout) && matchesPurpose(from, purpose())
}

func matchesFrom(from infrastartup.StartupReference, report infrarestart.RuntimeRestartReport, current infrastartup.StartupReference) bool {
	if report != (infrarestart.RuntimeRestartReport{}) && report.From != from {
		return false
	}
	return current == (infrastartup.StartupReference{}) || current == from
}

func observationFailure(failure infrapreparation.PreparationFailure) bool {
	const observations = infrapreparation.PreparationCauseRuntimeRestartPending | infrapreparation.PreparationCauseRuntimeQuiescenceBusy |
		infrapreparation.PreparationCauseLockBusy | infrapreparation.PreparationCauseDeadline | infrapreparation.PreparationCauseCanceled |
		infrapreparation.PreparationCauseUnknown | infrapreparation.PreparationCauseInFlight | infrapreparation.PreparationCauseStatusOperational | infrapreparation.PreparationCauseControlLimit
	return failure.Validate() == nil && !failure.IndependentFault && failure.Causes & ^observations == 0
}
