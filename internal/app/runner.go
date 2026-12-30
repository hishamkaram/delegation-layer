package app

import (
	"context"
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/runneroutput"

	"github.com/hishamkaram/delegation-layer/internal/app/providerlaunch"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerrecovery"

	"github.com/hishamkaram/delegation-layer/internal/app/guihelper"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	supervisorrunneridentity "github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	taskrunnerdeadline "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/runnerdeadline"
	taskrunnerpolicy "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/runnerpolicy"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/runnerobservation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/queuemaintenance"

	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"

	"github.com/hishamkaram/delegation-layer/internal/app/workerchild"

	"github.com/hishamkaram/delegation-layer/internal/app/launchgate"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerpermit"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"

	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
	"github.com/hishamkaram/delegation-layer/internal/app/lifetimediag"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RunRunner executes one saved task from the supervisor's exact root/task
// command. It shares the public runtime and never accepts a provider argv.
func RunRunner(args []string, stdout, stderr io.Writer, deps Dependencies) int {
	if handled, err := infrastructure.RunOwnerMode(context.Background(), args, nativeInfrastructureHost()); handled {
		if err != nil {
			return commandoutput.CLIError(stderr, supervisorfailure.Public("Infrastructure owner unavailable.", err), 1)
		}
		return 0
	}
	if code, handled := isolatedcmd.RunOwnerMode(args); handled {
		return code
	}
	deps = deps.withCapturedEnvironment()
	if code, handled := pueue.RunControlOwnerMode(args); handled {
		return code
	}
	if code, handled := lifetime.RunProcessGroupPinMode(args); handled {
		return code
	}
	if code, handled := launchgate.RunMode(args, stderr); handled {
		return code
	}
	if code, handled := guihelper.Run(args, func() (func(context.Context, string, bool) (*taskdir.Store, error), string) {
		store := deps.storeDependencies()
		return store.openContext, store.runnerExecutable
	}); handled {
		return code
	}
	parsed, err := runnerargs.Parse(args)
	if err != nil {
		return commandoutput.CLIError(stderr, err, 2)
	}
	if code, handled := runRunnerControlMode(parsed, stderr, deps); handled {
		return code
	}
	return runRunnerOutput(parsed, stdout, stderr, deps.normalized())
}

func runRunnerControlMode(parsed runnerargs.Values, stderr io.Writer, deps Dependencies) (int, bool) {
	switch {
	case parsed.QueueMaintenance:
		if err := runQueueMaintenance(parsed, deps.normalized()); err != nil {
			return commandoutput.CLIError(stderr, errors.New("supervisor maintenance unavailable"), 1), true
		}
		return 0, true
	case parsed.TerminalEvent:
		if err := runTerminalEvent(parsed, deps.normalized()); err != nil {
			return commandoutput.CLIError(stderr, errors.New("terminal event unavailable"), 1), true
		}
		return 0, true
	case parsed.Guardian:
		if err := runLifetimeGuardianMode(parsed, stderr, deps.normalized()); err != nil {
			return lifetimediag.GuardianFailure(stderr, err), true
		}
		return 0, true
	case parsed.Inspection:
		if err := runInspectionRunnerMode(parsed, deps.normalized()); err != nil {
			return commandoutput.CLIError(stderr, inspectionresult.Public(err), 1), true
		}
		return 0, true
	case parsed.WorkspaceOperation:
		if err := runWorkspaceOperationWorker(parsed, deps.normalized()); err != nil {
			return commandoutput.CLIError(stderr, err, 1), true
		}
		return 0, true
	default:
		return 0, false
	}
}

func runInspectionRunnerMode(parsed runnerargs.Values, deps Dependencies) error {
	if parsed.LifetimeChild {
		return runInspectionLifetimeChildMode(parsed, deps)
	}
	return runInspectionWorkerMode(parsed.Root, parsed.TaskID, parsed.Supervised, deps)
}

func runRunnerOutput(parsed runnerargs.Values, stdout, stderr io.Writer, deps Dependencies) int {
	result := runRunner(parsed, deps)
	return (runneroutput.Result{Response: result.response, Code: result.code, Err: result.err}).Write(stdout, stderr, parsed.JSON, parsed.LifetimeChild)
}

func runProvider(response controlresponse.Envelope, store *taskdir.Store, td *taskdir.TaskDir, req *taskspec.TaskRecord, profile PreparedProfile, client *pueue.Client, lifetimeChild *workerchild.Child, deps Dependencies) commandResult {
	runtime := providerlaunch.Runtime{
		Environment:      deps.Environment,
		Hooks:            deps.ExecutionHooks,
		RunnerExecutable: deps.RunnerExecutable,
		Fresh: func(root string, request taskspec.TaskRecord, meta metarecord.MetaRecord, scope execution.PreflightScope) (execution.Plan, error) {
			return freshPreflightProfile(deps, root, request, meta, scope)
		},
	}
	if err := runtime.Run(&response, store, td, req, profile, client, lifetimeChild); err != nil {
		return failed(response, err, 1)
	}
	return commandResult{response: response, code: 0}
}

func runRunner(parsed runnerargs.Values, deps Dependencies) (result commandResult) {
	deps = deps.withCapturedEnvironment()
	response := controlresponse.New("delegate-run")
	root, err := taskstatepath.ResolveRoot(parsed.Root)
	if err != nil {
		return failed(response, err, 1)
	}
	store, err := openStore(root, deps.storeDependencies(), false)
	if err != nil {
		return failed(response, err, 1)
	}
	defer func() { mergeCommandClose(&result, store.Close) }()
	td, err := store.OpenTask(parsed.TaskID)
	if err != nil {
		return failed(response, err, 1)
	}
	defer func() { mergeCommandClose(&result, td.Close) }()
	var lifetimeChild *workerchild.Child
	if parsed.LifetimeChild {
		lifetimeChild, err = workerchild.OpenTask(parsed, td)
		if err != nil {
			return failed(response, err, 1)
		}
		defer func() { mergeCommandClose(&result, lifetimeChild.Close) }()
	}
	return runPreparedRunner(response, parsed, deps, root, store, td, lifetimeChild)
}

func runPreparedRunner(response controlresponse.Envelope, parsed runnerargs.Values, deps Dependencies, root string, store *taskdir.Store, td *taskdir.TaskDir, lifetimeChild *workerchild.Child) (result commandResult) {
	response.RootID, response.TaskID = store.RootID, parsed.TaskID
	// The runner ends, recovers or refuses on these records, so it proves them.
	inspection, err := td.InspectDurableContext(context.Background())
	taskview.FillInspection(&response, inspection)
	if err != nil {
		return failed(response, err, 1)
	}
	req, meta, err := td.PreparedRecords()
	if err != nil {
		return failed(response, err, 1)
	}
	// Supervisor control keeps the caller's environment. Everything after this
	// point runs in the task's saved launch scope, including maintenance that
	// the runner's supervisor client starts.
	supervisorOptions := launchscope.OptionsForEnvironment(deps.SupervisorOptions, deps.Environment)
	deps, err = scopedDependencies(deps, meta.Environment, meta.EnvironmentRecorded)
	if err != nil {
		return failed(response, err, 1)
	}
	supervisorOptions = launchscope.OptionsWithMaintenanceScope(supervisorOptions, deps.Environment)
	if handled, recoveryErr := runnerrecovery.Handle(&response, td, inspection, req, meta); handled {
		if recoveryErr != nil {
			return failed(response, recoveryErr, 1)
		}
		return commandResult{response: response, code: 0}
	}
	if err = runnerpermit.RequireLifetime(req, lifetimeChild != nil); err != nil {
		return failed(response, err, 1)
	}
	_, err = prepareMatchedProfile(deps, root, *req, *meta)
	if err != nil {
		return failed(response, err, exitcode.Classify(err, 1))
	}
	taskSupervisorOptions := supervisorenv.OptionsWithEnvironment(supervisorOptions, meta.Environment)
	supervisorContext, cancelSupervisor := taskrunnerdeadline.SupervisorContextForRunner(req, taskSupervisorOptions)
	defer cancelSupervisor()
	client, observation, reconcileErr := runnerobservation.ForMode(supervisorContext, parsed.Supervised, root, &response, td, req, meta, observationSupervisorOptions(taskSupervisorOptions, deps.supervisorLookup(), deps.infrastructureRouting()))
	defer func() { supervisorclient.CloseMaintenance(client, result.err) }()
	if reconcileErr != nil {
		return failed(response, reconcileErr, 1)
	}
	if stateErr := taskrunnerpolicy.RunnerStartStateError(observation.State); stateErr != nil {
		return failed(response, stateErr, 1)
	}
	profile, err := prepareRunnerProfile(deps, root, td, store, *req, *meta)
	if err != nil {
		return failed(response, err, exitcode.Classify(err, 1))
	}
	return runProvider(response, store, td, req, profile, client, lifetimeChild, deps)
}

func prepareMatchedProfile(deps Dependencies, root string, req taskspec.TaskRecord, meta metarecord.MetaRecord) (PreparedProfile, error) {
	return admissionProfiles(deps).Match(root, req, meta)
}

func prepareRunnerProfile(deps Dependencies, root string, td *taskdir.TaskDir, store *taskdir.Store, req taskspec.TaskRecord, meta metarecord.MetaRecord) (PreparedProfile, error) {
	runnerOwnership, err := supervisorrunneridentity.RunnerOwnershipForTask(root, td, &meta)
	if err != nil {
		return PreparedProfile{}, err
	}
	return prepareMatchedProfileForRunner(deps, root, req, meta, store, "", runnerOwnership)
}

func runTerminalEvent(parsed runnerargs.Values, deps Dependencies) error {
	return queuemaintenance.RunTerminalEventWithRuntime(parsed.Root, parsed.PueueID, parsed.ExitCode, supervisorAdmissionOptions(deps, deps.SupervisorOptions))
}

func runQueueMaintenance(parsed runnerargs.Values, deps Dependencies) error {
	return queuemaintenance.RunQueueMaintenanceWithRuntime(parsed.Root, supervisorAdmissionOptions(deps, deps.SupervisorOptions))
}
