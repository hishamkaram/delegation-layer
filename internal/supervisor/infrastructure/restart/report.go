package restart

import (
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

type RuntimeRestartPhase string

const (
	RuntimeRestartRequested         RuntimeRestartPhase = "requested"
	RuntimeRestartShutdownPending   RuntimeRestartPhase = "shutdown_pending"
	RuntimeRestartDaemonClosed      RuntimeRestartPhase = "daemon_closed"
	RuntimeRestartSuccessorAccepted RuntimeRestartPhase = "successor_accepted"
	RuntimeRestartReady             RuntimeRestartPhase = "ready"
)

// RuntimeRestartReport is a validated observation of the control journal.
// Neither this projection nor a ready phase establishes provider authentication.
type RuntimeRestartReport struct {
	From      infrastartup.StartupReference `json:"from"`
	Phase     RuntimeRestartPhase           `json:"phase"`
	Successor infrastartup.StartupReference `json:"successor,omitzero"`
}

func (r RuntimeRestartReport) Validate() error {
	if r == (RuntimeRestartReport{}) {
		return nil
	}
	if err := r.From.Validate(); err != nil {
		return err
	}
	switch r.Phase {
	case RuntimeRestartRequested, RuntimeRestartShutdownPending, RuntimeRestartDaemonClosed:
		if r.Successor != (infrastartup.StartupReference{}) {
			return infraorigin.ErrIdentity
		}
	case RuntimeRestartSuccessorAccepted, RuntimeRestartReady:
		if err := r.Successor.Validate(); err != nil {
			return err
		}
		if r.Successor.Sequence <= r.From.Sequence {
			return infraorigin.ErrIdentity
		}
	default:
		return infraorigin.ErrIdentity
	}
	return nil
}

func (r RuntimeRestartReport) ValidateCondition(condition infradisposition.PreparationCondition) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if r != (RuntimeRestartReport{}) && condition == infradisposition.PreparationOK && r.Phase != RuntimeRestartDaemonClosed && r.Phase != RuntimeRestartReady {
		return infraorigin.ErrIdentity
	}
	return nil
}

// A disposition reports supervisor readiness. Quiescence, shutdown and an
// accepted successor do not establish it, including in partial error results.
func (r RuntimeRestartReport) ValidateDisposition(disposition infradisposition.Disposition) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if disposition != (infradisposition.Disposition{}) && r.Phase != RuntimeRestartReady {
		return infraorigin.ErrIdentity
	}
	return nil
}
