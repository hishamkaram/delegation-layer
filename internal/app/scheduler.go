package app

import (
	"context"
	"io"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleaccess"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduledispatch"

	"github.com/hishamkaram/delegation-layer/internal/app/schedulercleanup"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleattempt"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulehook"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleobservation"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleresult"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulerloop"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulerretention"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	taskcollection "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskstatus"

	"github.com/hishamkaram/delegation-layer/internal/app/schedulerhost"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"

	"github.com/hishamkaram/delegation-layer/internal/app/schedulermigration"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func runSchedulerCommand(ctx context.Context, a Arguments, deps Dependencies, stderr io.Writer) commandResult {
	switch a.SchedulerAction {
	case "migrate":
		return commandOutcome(schedulermigration.Run(ctx, a.Root, deps.storeDependencies().openContext))
	case "serve":
		return serveScheduler(ctx, a, deps, stderr)
	case "status", "stop":
		return commandOutcome(schedulerhost.Control(ctx, a.Values, func() predicate.Registry { return deps.storeDependencies().registry() }))
	default:
		return runScheduler(ctx, a, deps, stderr)
	}
}

func serveScheduler(ctx context.Context, a Arguments, deps Dependencies, stderr io.Writer) commandResult {
	startup := schedulerhost.Startup{
		Handoff:          installationupgrade.SchedulerHandoff,
		RunnerExecutable: deps.RunnerExecutable, Environment: deps.Environment,
		Open: func(ctx context.Context, root string, create bool) (*taskdir.Store, error) {
			return openStoreContext(ctx, root, deps.storeDependencies(), create)
		},
		Retention: func(root string, pin schedulerhost.PinRoot, olderThan string, age time.Duration) hostretention.Config {
			return schedulerRetention(root, pin, olderThan, age, deps, stderr)
		},
	}
	return commandOutcome(startup.Serve(ctx, a.Values))
}

func runScheduler(ctx context.Context, a Arguments, deps Dependencies, stderr io.Writer) commandResult {
	startup := schedulerloop.Startup{
		Resident: a.schedulerResident, ReadFD: a.schedulerHostReadFD, WriteFD: a.schedulerHostWriteFD,
		Ownership: func() string { return selection.RequestedRunnerOwnership(supervisorAdmissionSelection(a, deps)) },
		Open: func(ctx context.Context, root string, create bool) (*taskdir.Store, error) {
			return openStoreContext(ctx, root, deps.storeDependencies(), create)
		},
		Loop: func(runCtx context.Context, root, rootID string, schedules contract.Store) error {
			runtimeDeps := deps
			runtimeDeps.SupervisorOptions.WaitForPendingClose = true
			runtimeDeps = runtimeDeps.withCapturedEnvironmentContext(runCtx)
			acquire := func() schedulerloop.Tasks {
				return schedulerTasks{root: root, rootID: rootID, arguments: a, dependencies: runtimeDeps, routing: runtimeDeps.infrastructureRouting()}
			}
			hooks := schedulehook.Runner{RunnerExecutable: runtimeDeps.RunnerExecutable, Environment: runtimeDeps.Environment}
			return schedulerloop.Execute(runCtx, schedules, a.schedulerResident, acquire, hooks, stderr)
		},
	}
	return commandOutcome(startup.Run(ctx, a.Root))
}

// schedulerRetention composes opt-in automatic task history retention for
// scheduler serve. Each run is the manual `tasks prune --apply` transaction,
// in-process, except that it requires the root bootstrap lease. The host owns
// cadence; schedulerretention owns classification and the stderr summary.
func schedulerRetention(root string, pin schedulerhost.PinRoot, olderThan string, age time.Duration, deps Dependencies, stderr io.Writer) hostretention.Config {
	if olderThan == "" {
		return hostretention.Config{}
	}
	// A resident owner joins the supervisor client's pending close before it
	// reports, so no queue observation outlives the host's H lease.
	deps.SupervisorOptions.WaitForPendingClose = true
	execute := productionPruneEnvironment(deps).Automatic(root, pin, age, func() predicate.Registry { return deps.storeDependencies().registry() })
	return schedulerretention.Config(olderThan, execute, stderr)
}

// schedulerTasks adapts the existing lifecycle to the loop's narrow port. Each
// invocation has its own store and control scope; no dispatch state is shared.
type schedulerTasks struct {
	root         string
	rootID       string
	arguments    Arguments
	dependencies Dependencies
	routing      configuration.OwnerRouting
}

func (tasks schedulerTasks) openStore(root string, _ bool) (*taskdir.Store, error) {
	deps := tasks.dependencies.storeDependencies()
	return scheduleaccess.Open(root, tasks.rootID, deps.registry, deps.remoteRootPin)
}

func (tasks schedulerTasks) Dispatch(request schedulerruntime.DispatchRequest) (schedulerruntime.TaskState, error) {
	arguments := tasks.arguments
	team, budget := scheduledispatch.Bind(&arguments.Values, tasks.root, request)
	arguments.teamTarget = team
	options := dispatchOptions(tasks.dependencies, false)
	options.OpenStore = tasks.openStore
	options.Creation.Admission.Supervisor.Routing = tasks.routing
	intent := dispatchRequest(arguments, tasks.dependencies)
	intent.BudgetIntent = budget
	dispatched := tasklifecycle.Dispatch(intent, options)
	projected := dispatchCommandResult(dispatched)
	return scheduleattempt.Observe(request.TaskID, projected.response.TaskRecord, projected.err, tasks.Observe)
}

func (tasks schedulerTasks) Observe(id string) (state schedulerruntime.TaskState, resultErr error) {
	store, err := tasks.openStore(tasks.root, false)
	if err != nil {
		return state, err
	}
	defer func() { schedulercleanup.CloseObservation(&state, &resultErr, store) }()
	return tasks.observer().Observe(store, id, func(store *taskdir.Store, td *taskdir.TaskDir) (taskstatus.StatusResult, error) {
		options := observationSupervisorOptions(tasks.dependencies.supervisorControlScope(), tasks.dependencies.supervisorLookup(), tasks.routing)
		return taskstatus.Status(store, td, options, tasks.dependencies.RunnerExecutable, tasks.dependencies.Catalog)
	})
}

func (tasks schedulerTasks) observer() scheduleobservation.Observer {
	return scheduleobservation.Observer{
		Root: tasks.root,
		CollectionOptions: func() taskcollection.CollectionOptions {
			return tasks.dependencies.storeDependencies().collectionOptions(0)
		},
	}
}

func (tasks schedulerTasks) ReadResult(ctx context.Context, o scheduleoccurrence.Occurrence) (scheduleoccurrence.ResultFact, error) {
	return scheduleresult.ReadAtRoot(ctx, tasks.root, tasks.rootID, func() predicate.Registry { return tasks.dependencies.storeDependencies().registry() }, schedulercleanup.Classify, o)
}
