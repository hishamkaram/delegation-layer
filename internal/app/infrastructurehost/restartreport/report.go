package restartreport

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Project(observed restartstate.PrivateRuntimeRestartObservation, expected infrarestart.RuntimeRestartReference) (infrarestart.RuntimeRestartReport, error) {
	if observed == (restartstate.PrivateRuntimeRestartObservation{}) {
		return infrarestart.RuntimeRestartReport{}, nil
	}
	from, err := infrarestart.ParseRuntimeRestartReference(string(observed.From))
	if err != nil || from != expected {
		return infrarestart.RuntimeRestartReport{}, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	report := infrarestart.RuntimeRestartReport{From: from.Startup}
	switch observed.Phase {
	case restartstate.RuntimeRestartRequested:
		report.Phase = infrarestart.RuntimeRestartRequested
	case restartstate.RuntimeRestartShutdownPending:
		report.Phase = infrarestart.RuntimeRestartShutdownPending
	case restartstate.RuntimeRestartDaemonClosed:
		report.Phase = infrarestart.RuntimeRestartDaemonClosed
	case restartstate.RuntimeRestartSuccessorAccepted:
		report.Phase = infrarestart.RuntimeRestartSuccessorAccepted
	case restartstate.RuntimeRestartReady:
		report.Phase = infrarestart.RuntimeRestartReady
	default:
		return infrarestart.RuntimeRestartReport{}, infraorigin.ErrIdentity
	}
	if observed.Successor != "" {
		successor, parseErr := infrarestart.ParseRuntimeRestartReference(string(observed.Successor))
		if parseErr != nil || successor.RootID != expected.RootID {
			return infrarestart.RuntimeRestartReport{}, prooferr.Classify(infraorigin.ErrIdentity, parseErr)
		}
		report.Successor = successor.Startup
	}
	if err = report.Validate(); err != nil {
		return infrarestart.RuntimeRestartReport{}, err
	}
	return report, nil
}
