package preparation

import (
	"errors"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// PreparationOutcome retains one immutable verified reply, independently of
// transport and Close errors returned by its consumer. Zero means no verified
// reply. References and observations do not certify live readiness.
type PreparationOutcome struct {
	Condition      infradisposition.PreparationCondition `json:"condition,omitempty"`
	Startup        infrastartup.StartupReference         `json:"startup,omitzero"`
	Disposition    infradisposition.Disposition          `json:"disposition,omitzero"`
	Report         ManualMigrationReport                 `json:"report,omitzero"`
	RuntimeRestart infrarestart.RuntimeRestartReport     `json:"runtime_restart,omitzero"`
	Failure        PreparationFailure                    `json:"failure,omitzero"`
}

// Validate checks data shape and the shared report table, not action-specific
// success requirements. Those belong to the wire operation's consumer.
func (o PreparationOutcome) Validate() error {
	if o == (PreparationOutcome{}) {
		return nil
	}
	if err := o.Condition.Validate(); err != nil {
		return err
	}
	if o.Startup != (infrastartup.StartupReference{}) {
		if err := o.Startup.Validate(); err != nil {
			return err
		}
	}
	if o.Disposition != (infradisposition.Disposition{}) {
		if err := o.Disposition.Validate(); err != nil {
			return err
		}
	}
	if err := o.Failure.Validate(); err != nil {
		return err
	}
	if o.RuntimeRestart != (infrarestart.RuntimeRestartReport{}) {
		if err := o.RuntimeRestart.ValidateDisposition(o.Disposition); err != nil {
			return err
		}
	}
	return errors.Join(o.Report.ValidateCondition(o.Condition), o.RuntimeRestart.ValidateCondition(o.Condition))
}

// PreparationRequest carries one purpose, its context selection and an optional
// initial-result selector. The original intent owns purpose; the selector only
// asks for that owner's retained outcome and never authorizes a host operation.
type PreparationRequest struct {
	Operation        infrastartup.InitialOperation      `json:"operation,omitzero"`
	Context          infralaunch.LaunchContextReference `json:"context,omitzero"`
	InitialResultFor infrastartup.StartupReference      `json:"initial_result_for,omitzero"`
}

// Validate runs before dial against the independently selected expected owner.
// A zero context selects that owner's recorded default context.
func (r PreparationRequest) Validate(rootID string, expected infrastartup.StartupReference) error {
	if err := expected.Validate(); err != nil {
		return err
	}
	if err := r.Operation.Validate(rootID); err != nil {
		return err
	}
	if r.Context != (infralaunch.LaunchContextReference{}) {
		if err := r.Context.Validate(); err != nil {
			return err
		}
	}
	if r.InitialResultFor != (infrastartup.StartupReference{}) && r.InitialResultFor != expected {
		return infraorigin.ErrIdentity
	}
	return nil
}

// Normalized returns a validated copy, preserving the caller's immutable data.
func (r PreparationRequest) Normalized(rootID string, expected infrastartup.StartupReference) (PreparationRequest, error) {
	if err := r.Validate(rootID, expected); err != nil {
		return PreparationRequest{}, err
	}
	r.Operation = r.Operation.Normalized()
	return r, nil
}

// EstablishedOwner is data returned by establishment. Its nonzero Owner names
// the attempt to contact; InitialResultFor, when set, selects that same attempt.
type EstablishedOwner struct {
	Owner            infrastartup.StartupReference `json:"owner"`
	InitialResultFor infrastartup.StartupReference `json:"initial_result_for,omitzero"`
}

func (o EstablishedOwner) Validate() error {
	if err := o.Owner.Validate(); err != nil {
		return err
	}
	if o.InitialResultFor != (infrastartup.StartupReference{}) && o.InitialResultFor != o.Owner {
		return infraorigin.ErrIdentity
	}
	return nil
}
