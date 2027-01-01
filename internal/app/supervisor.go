package app

import (
	"context"
	"os"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	sessionobserve "github.com/hishamkaram/delegation-layer/internal/app/runtimesession/observe"

	supervisorconfigpath "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/configpath"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand"
	upgradeclientfailure "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/clientfailure"
	upgradepredecessorcheck "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/predecessorcheck"
	upgradeselection "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/selection"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradejournal"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/hishamkaram/delegation-layer/internal/app/restartcommand"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorbootstrap"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorinstallation"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorstatus"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisortransition"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorroot"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func supervisorCommand(a Arguments, deps Dependencies) (result commandResult) {
	if a.SupervisorAction == "status" && a.SupervisorUpgradePredecessor != "" {
		return supervisorUpgradePredecessor(context.Background(), a, deps)
	}
	if a.SupervisorAction == "restart" {
		return supervisorRuntimeRestart(a, deps)
	}
	if a.SupervisorAction == "status" && a.SupervisorRuntimeRestart {
		return supervisorRuntimeRestartPreflight(a, deps)
	}
	if a.SupervisorAction == "ensure-owner" {
		return supervisorEnsureOwner(a, deps)
	}
	if a.SupervisorAction == "stop-owner" {
		return supervisorOwnerStop(a, deps)
	}
	response := supervisorview.New(a.SupervisorAction)
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return commandOutcome(supervisorview.RootCause(response, "supervisor state root is unavailable", err))
	}
	if a.SupervisorAction == "status" {
		return supervisorStatus(root, deps, response)
	}
	return supervisorMigrate(root, deps, response)
}

func supervisorStatus(root string, deps Dependencies, response controlresponse.Envelope) (result commandResult) {
	defer func() {
		supervisorinstallation.Observe(root, deps.supervisorLookup, result.response, result.code)
		sessionobserve.Attach(context.Background(), root, func() pueue.Options { return supervisorControlOptions(deps) }, &result.response)
	}()
	options := supervisorControlOptions(deps)
	controlContext, cancel := supervisortime.ControlContext(options)
	defer cancel()
	store, err := openStoreContext(controlContext, root, deps.storeDependencies(), false)
	if supervisorroot.Absent(root, err) {
		return commandOutcome(supervisorview.NotInitialized(response))
	}
	if err != nil {
		return commandOutcome(supervisorview.RootCause(response, "supervisor state root is unavailable", err))
	}
	defer func() { mergeCommandClose(&result, store.Close) }()
	return commandOutcome(supervisorstatus.Observe(controlContext, store, root, deps.supervisorLookup, options, response))
}

func supervisorControlOptions(deps Dependencies) pueue.Options {
	options := deps.supervisorControlScope()
	if options.ObservationTimeout == 0 {
		options.ObservationTimeout = pueue.DefaultObservationTimeout
	}
	return options
}

func supervisorMigrate(root string, deps Dependencies, response controlresponse.Envelope) (result commandResult) {
	defer func() {
		supervisorinstallation.Observe(root, deps.supervisorLookup, result.response, result.code)
		sessionobserve.Attach(context.Background(), root, func() pueue.Options { return supervisorControlOptions(deps) }, &result.response)
	}()
	options := supervisorControlOptions(deps)
	controlContext, cancel := supervisortime.ControlContext(options)
	defer cancel()
	store, err := openStoreContext(controlContext, root, deps.storeDependencies(), false)
	if supervisorroot.Absent(root, err) {
		return commandOutcome(supervisorview.NotInitialized(response))
	}
	if err != nil {
		return commandOutcome(supervisorview.RootCause(response, "supervisor state root could not be opened", err))
	}
	defer func() { closeObservationStore(&result, store) }()
	return commandOutcome(supervisortransition.Migrate(controlContext, store, response, deps.supervisorLookup, options, deps.infrastructureRouting))
}

// supervisorBootstrapOwner prepares the first owner of the root ensure-owner
// already resolved; it never resolves the root argument again.
func supervisorBootstrapOwner(parent context.Context, root string, deps Dependencies) (result commandResult) {
	response := controlresponse.New("supervisor")
	options := supervisorControlOptions(deps)
	ctx, cancel := supervisortime.ControlContextWithParent(parent, options)
	defer cancel()
	store, err := openStoreContext(ctx, root, deps.storeDependencies(), true)
	if err != nil {
		return failed(response, err, 1)
	}
	defer func() { mergeCommandClose(&result, store.Close) }()
	control := supervisorcontrol.ControlRuntime{Options: options, Lookup: deps.supervisorLookup(), Routing: deps.infrastructureRouting()}
	return commandOutcome(supervisorbootstrap.Prepare(ctx, store, response, control))
}

func supervisorRuntimeRestart(a Arguments, deps Dependencies) commandResult {
	runtime := restartcommand.Runtime{
		Options: func() pueue.Options { return supervisorControlOptions(deps) }, Lookup: deps.supervisorLookup, Routing: deps.infrastructureRouting,
		Open: func(ctx context.Context, root string, create bool) (*taskdir.Store, error) {
			return openStoreContext(ctx, root, deps.storeDependencies(), create)
		},
	}
	return commandOutcome(runtime.Restart(a.Values))
}

func supervisorRuntimeRestartPreflight(a Arguments, deps Dependencies) commandResult {
	return commandOutcome(restartcommand.Preflight(a.Values, func() pueue.Options { return supervisorControlOptions(deps) }, func() predicate.Registry { return deps.storeDependencies().registry() }))
}

func supervisorAdmissionSelection(a Arguments, deps Dependencies) configuration.AdmissionSelection {
	return configuration.AdmissionSelection{Runner: a.Runner, RunnerOwnership: a.runnerOwnership, ConfigPath: a.PueueConfig, EnvironmentConfigPath: supervisorconfigpath.EnvironmentConfigPath(deps.Environment), SavedSupervisor: a.savedSupervisor}
}

func supervisorAdmissionOptions(deps Dependencies, control pueue.Options) configuration.AdmissionOptions {
	return configuration.AdmissionOptions{RunnerExecutable: deps.RunnerExecutable, InitialExecutable: deps.InitialSupervisorExecutable, Environment: deps.Environment, Control: control, Routing: deps.infrastructureRouting(), OpenStore: openNativeSupervisorStore}
}

// openNativeSupervisorStore retains the native interpreter composition used
// by saved-endpoint recovery, independent of a command's preparation catalog.
func openNativeSupervisorStore(ctx context.Context, root string) (*taskdir.Store, error) {
	return openStoreContext(ctx, root, Dependencies{}.storeDependencies(), false)
}

func supervisorEnsureOwner(a Arguments, deps Dependencies) (result commandResult) {
	return supervisorEnsureOwnerContext(context.Background(), a, deps.withCapturedEnvironment(), "")
}

func supervisorEnsureOwnerContext(parent context.Context, a Arguments, deps Dependencies, expectedRoot string) (result commandResult) {
	response := supervisorview.New("ensure-owner")
	precontact := true
	// Pre-routing failures also describe only work attempted by this client.
	defer func() {
		if precontact {
			upgradeclientfailure.AttachPrecontact(result.response.SupervisorControl, result.err)
		}
	}()
	if parent == nil {
		return commandOutcome(supervisorview.Cause(response, "supervisor upgrade context is unavailable", os.ErrInvalid, 1))
	}
	options := supervisorControlOptions(deps)
	ctx, cancel := supervisortime.ControlContextWithParent(parent, options)
	defer cancel()
	if err := deps.invocationSource.ValidateUpgrade(ctx); err != nil {
		return commandOutcome(supervisorview.Cause(response, "supervisor upgrade invocation is unavailable", err, 1))
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return commandOutcome(supervisorview.RootCause(response, "supervisor root is unavailable", err))
	}
	// The observation describes the root this command acted on, never a
	// second resolution of its argument.
	defer func() {
		sessionobserve.Attach(parent, root, func() pueue.Options { return supervisorControlOptions(deps) }, &result.response)
	}()
	plain := expectedRoot == "" && !a.SupervisorPrepareUpgrade && a.SupervisorCompleteUpgrade == "" && a.SupervisorAbandonUpgrade == "" && !a.SupervisorRefreshOwner
	store, bootstrap, err := upgradejournal.OpenStore(ctx, root, deps.storeDependencies().registry(), plain)
	if err != nil {
		return commandOutcome(supervisorview.RootCause(response, "upgrade requires a valid existing root", err))
	}
	if bootstrap {
		precontact = false
		return supervisorBootstrapOwner(ctx, root, deps)
	}
	defer func() {
		result = commandOutcome(upgradeclientfailure.CloseStore(result.response, result.code, result.err, precontact, store.Close))
	}()
	response.RootID = store.RootID
	if expectedRoot != "" {
		observed, tokenErr := store.RootTokenContext(ctx)
		if tokenErr != nil || observed != expectedRoot {
			return commandOutcome(supervisorview.Cause(response, "supervisor root identity changed", prooferr.Classify(taskfault.ErrIdentityMismatch, tokenErr), 1))
		}
	}
	precontact = false
	return supervisorEnsureOpened(ctx, a, deps, store)
}

func supervisorEnsureOpened(ctx context.Context, a Arguments, deps Dependencies, store *taskdir.Store) commandResult {
	return commandOutcome(upgradeRuntime(deps).Ensure(ctx, a.Values, store, upgradeselection.Request(a.Values), a.SupervisorRefreshOwner))
}

// The Gateway bridge selects an explicit owner intent after validating the
// same opened root. Public refresh-only arguments retain their Status meaning.
func upgradeRuntime(deps Dependencies) upgradecommand.Runtime {
	return upgradecommand.Runtime{
		Options: func() pueue.Options { return supervisorControlOptions(deps) }, Lookup: deps.supervisorLookup, Routing: deps.infrastructureRouting,
	}
}

func supervisorUpgradePredecessor(parent context.Context, a Arguments, deps Dependencies) commandResult {
	return commandOutcome(upgradepredecessorcheck.Predecessor(parent, a.Values, func() pueue.Options { return supervisorControlOptions(deps) }, func() predicate.Registry { return deps.storeDependencies().registry() }))
}
