package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/nativecallbacks"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisormigration"

	"github.com/hishamkaram/delegation-layer/internal/app/ownerstop"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	ownershutdown "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/shutdown"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stop"
)

type nativeInfrastructureStores struct{}

func (nativeInfrastructureStores) OpenNative(ctx context.Context, root string) (*taskdir.Store, error) {
	return openNativeSupervisorStore(ctx, root)
}

func (nativeInfrastructureStores) RetainsStore(cause error, store *taskdir.Store) bool {
	return storecustody.Retained(cause, store)
}

func nativeInfrastructureHost() infrastructurehost.Host {
	return infrastructurehost.NewHost(nativecallbacks.Default(), nativeInfrastructureStores{}, supervisormigration.Migration{})
}

func (d Dependencies) infrastructureRouting() supervisorconfiguration.OwnerRouting {
	if d.ownerRouting != nil {
		return d.ownerRouting
	}
	return infrastructurehost.NewRouting(d.invocationSource, d.RunnerExecutable)
}

func (d storeDependencies) infrastructureRouting() supervisorconfiguration.OwnerRouting {
	if d.ownerRouting != nil {
		return d.ownerRouting
	}
	return infrastructurehost.NewRouting(d.invocationSource, d.runnerExecutable)
}

// Stop retains its existing exact external endpoint checks. Private recovery
// uses the committed stop locator and independent routing; an unknown contact
// cannot become a local daemon Start or a repeated queue mutation.
func (d Dependencies) supervisorControlClientOpener() stop.ControlClientOpener {
	routing := d.infrastructureRouting()
	return func(ctx context.Context, root string, saved supervisorref.SupervisorRef, source infrabinding.SavedBindingSource, options pueue.Options, lookup installation.ExecutableLookup) (*pueue.Client, error) {
		if !supervisorroot.IsPrivateConfig(root, saved.ConfigPath) {
			return supervisorbinding.NewControlClient(ctx, root, saved, options, lookup)
		}
		runtime := supervisorcontrol.ControlRuntime{Options: options, Lookup: lookup, Routing: routing, OpenStore: openNativeSupervisorStore}
		return runtime.OpenSaved(ctx, root, saved, source)
	}
}

func supervisorOwnerStop(a Arguments, deps Dependencies) (result commandResult) {
	response := controlresponse.New("supervisor")
	response.SupervisorOwner = &ownerstop.Response{Action: "stop-owner", OwnerStopResult: ownerstatus.OwnerStopResult{State: ownerstatus.OwnerStopUnknown, ProcessClosure: ownerstatus.OwnerProcessUnknown}}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, supervisorfailure.Public("infrastructure owner state root is unavailable", err), 1)
	}
	ctx, cancel := supervisortimeout.ControlContext(supervisorControlOptions(deps))
	defer cancel()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, deps.storeDependencies().registry())
	if pathstate.OnlyMissing(err) {
		response.SupervisorOwner.State = ownerstatus.OwnerNotInitialized
		return commandResult{response: response}
	}
	if err != nil {
		return failed(response, supervisorfailure.Public("infrastructure owner state root is unavailable", err), 1)
	}
	defer func() { mergeCommandClose(&result, reader.Close) }()
	response.RootID = reader.RootID()
	observed, err := ownershutdown.StopOwnerServing(ctx, reader)
	response.SupervisorOwner.OwnerStopResult = observed
	if err != nil {
		return failed(response, supervisorfailure.Public("infrastructure owner stop reported a control or observation fault", err), 1)
	}
	if observed.State == ownerstatus.OwnerStopBusy {
		return commandResult{response: response, code: 3}
	}
	return commandResult{response: response}
}
