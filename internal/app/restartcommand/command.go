package restartcommand

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/listing"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/runtimerestart"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Runtime struct {
	Options func() pueue.Options
	Lookup  func() installation.ExecutableLookup
	Routing func() configuration.OwnerRouting
	Open    func(context.Context, string, bool) (*taskdir.Store, error)
}

func (runtime Runtime) Restart(a commandinput.Values) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := supervisorview.New("restart")
	from, err := infrarestart.ParseRuntimeRestartReference(a.SupervisorFromStartup)
	if err != nil {
		return supervisorview.Cause(response, "restart startup token is invalid", err, 2)
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return supervisorview.RootCause(response, "restart state root is unavailable", err)
	}
	options := runtime.Options()
	ctx, cancel := supervisortime.ControlContext(options)
	defer cancel()
	store, err := runtime.Open(ctx, root, false)
	if err != nil {
		return supervisorview.RootCause(response, "restart requires an existing state root", err)
	}
	defer func() {
		if !storecustody.Retained(resultErr, store) {
			result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, store.Close())
		}
	}()
	response.RootID = store.RootID
	response.SupervisorControl.RuntimeRestart = &runtimerestart.Response{FromStartup: a.SupervisorFromStartup}
	control := supervisorcontrol.ControlRuntime{Options: options, Lookup: runtime.Lookup(), Routing: runtime.Routing()}
	_, report, cause := control.RestartOwn(ctx, store, from)
	result, exitCode, resultErr = Finish(response, from, report, cause)
	if resultErr != nil && result.SupervisorControl.NextAction == "stop_and_report" {
		// The owner's reply cannot carry the name of an entry that it refused.
		if found := listing.Check(ctx, store); found != nil {
			resultErr = listing.Beside(result.SupervisorControl, resultErr, found)
		}
	}
	return result, exitCode, resultErr
}

func Preflight(a commandinput.Values, control func() pueue.Options, registry func() predicate.Registry) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := supervisorview.New("status")
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return supervisorview.RootCause(response, "restart state root is unavailable", err)
	}
	ctx, cancel := supervisortime.ControlContext(control())
	defer cancel()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		return supervisorview.RootCause(response, "restart preflight requires an existing state root", err)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, reader.Close())
	}()
	response.RootID = reader.RootID()
	return Observe(ctx, root, reader, response)
}
