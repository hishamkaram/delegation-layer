package control

import (
	"context"
	"errors"
	"os"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RuntimeRestartRouting is the explicit restart capability. Ordinary admission
// routing need not implement it. The target journal remains the state owner.
type RuntimeRestartRouting interface {
	RestartOwn(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrarestart.RuntimeRestartReference) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error)
}

// RestartOwn borrows store and routes the exact original startup once. Contact
// uncertainty never authorizes local recovery, another root, or another launch.
func (r ControlRuntime) RestartOwn(ctx context.Context, store *taskdir.Store, from infrarestart.RuntimeRestartReference) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
	if ctx == nil || store == nil {
		return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, os.ErrInvalid
	}
	if err := from.Validate(); err != nil {
		return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, err
	}
	operation, cancel := supervisortime.ControlContextWithParent(ctx, r.Options)
	defer cancel()
	pin, err := store.PinRootContext(operation)
	if err != nil {
		return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, err
	}
	if pin.RootID() != from.RootID {
		return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, taskfault.ErrIdentityMismatch
	}
	routing, ok := r.Routing.(RuntimeRestartRouting)
	if !ok {
		return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, ErrInfrastructureAuthorityUnavailable
	}
	selected, err := r.captureLaunchContext(pin)
	if err != nil {
		return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, err
	}
	disposition, report, contactErr := routing.RestartOwn(operation, store, selected, from)
	err = errors.Join(contactErr, CheckInfrastructureTarget(operation, store, pin))
	if report == (infrarestart.RuntimeRestartReport{}) {
		if err == nil {
			err = infraorigin.ErrIdentity
		}
		return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, err
	}
	if report.From != from.Startup {
		return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	if disposition != (infradisposition.Disposition{}) {
		if invalid := disposition.Validate(); invalid != nil {
			return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, errors.Join(err, invalid)
		}
	}
	if invalid := report.ValidateDisposition(disposition); invalid != nil {
		return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, errors.Join(err, invalid)
	}
	return disposition, report, err
}
