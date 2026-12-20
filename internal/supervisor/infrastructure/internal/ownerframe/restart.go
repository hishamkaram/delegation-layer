package ownerframe

import (
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func (r OwnerReply) validateRuntimeRestartResult() error {
	if err := r.RuntimeRestart.ValidateCondition(infradisposition.PreparationCondition(r.Code)); err != nil {
		return err
	}
	if r.Action != OwnerRuntimeRestart {
		if r.RuntimeRestart != (infrarestart.RuntimeRestartReport{}) {
			return infraorigin.ErrIdentity
		}
		return nil
	}
	if err := r.RuntimeRestart.ValidateDisposition(r.Disposition); err != nil {
		return err
	}
	if r.Code == OwnerOK && r.RuntimeRestart == (infrarestart.RuntimeRestartReport{}) {
		return infraorigin.ErrIdentity
	}
	if r.RuntimeRestart == (infrarestart.RuntimeRestartReport{}) {
		return nil
	}
	if r.RuntimeRestart.From != r.RestartFrom {
		return infraorigin.ErrIdentity
	}
	if r.RuntimeRestart.Successor != (infrastartup.StartupReference{}) && r.RuntimeRestart.Successor != r.OwnerRef {
		return infraorigin.ErrIdentity
	}
	return nil
}

func (r OwnerReply) validateRuntimeRestartPreflight() error {
	if r.Action != OwnerRuntimeRestartPreflight {
		if r.RestartPreflight != (infrarestart.RuntimeRestartPreflight{}) {
			return infraorigin.ErrIdentity
		}
		return nil
	}
	if r.RestartPreflight == (infrarestart.RuntimeRestartPreflight{}) {
		if r.Code == OwnerOK {
			return infraorigin.ErrIdentity
		}
		return nil
	}
	if err := r.RestartPreflight.Validate(); err != nil {
		return err
	}
	if r.RestartPreflight.From != (infrarestart.RuntimeRestartReference{RootID: r.RootID, Startup: r.OwnerRef}) || r.Code != OwnerOK && r.RestartPreflight.Custody != infrarestart.RuntimeRestartCustodyUnknown {
		return infraorigin.ErrIdentity
	}
	return nil
}
