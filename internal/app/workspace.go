package app

import (
	"context"
	"errors"
	"fmt"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/workspaceobservation"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionlifetime"
	"github.com/hishamkaram/delegation-layer/internal/admission/workspaceruntime"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommandworker"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceuse"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func workspaceCommand(a Arguments, deps Dependencies) (result commandResult) {
	return workspaceCommandContext(context.Background(), a, deps)
}

func workspaceCommandContext(parent context.Context, a Arguments, deps Dependencies) (result commandResult) {
	deps = deps.withCapturedEnvironmentContext(parent)
	response := controlresponse.New("workspace")
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 2)
	}
	store, err := openStoreContext(parent, root, deps.storeDependencies(), false)
	if err != nil {
		return failed(response, err, 1)
	}

	return commandOutcome(workspacecommand.Execute(parent, a.Values, store, response, func() workspacesubmission.OperationOptions {
		return workspaceRuntimeOptions(deps)
	}))
}

func workspaceRuntimeOptions(deps Dependencies) workspacesubmission.OperationOptions {
	return workspacesubmission.OperationOptions{ObservationTimeout: deps.SupervisorOptions.ObservationTimeout, RecoverInspection: inspectionlifetime.RecoverInspectionLifetime, Runtime: workspaceruntime.NewWorkspaceRuntime(supervisorAdmissionOptions(deps, deps.SupervisorOptions)), Environment: deps.Environment}
}

// wakeManagedTaskWorkspace resumes only the capture obligation recorded before
// submission. It never creates or retries provider work. The nonblocking use
// lease prevents queue-maintenance completion from waiting on its own caller.
// environment is the observing command's captured launch scope; auxiliary
// helpers it submits run there. Nil is a missing capture, not the process
// environment; a nonnil empty scope is explicit and kept.
func wakeManagedTaskWorkspace(ctx context.Context, store *taskdir.Store, td *taskdir.TaskDir, environment []string) (resultErr error) {
	request, meta, err := td.PreparedRecords()
	if err != nil {
		return err
	}
	if request.Workspace == nil {
		return nil
	}
	if environment == nil {
		return fmt.Errorf("%w: workspace wake launch environment was not captured", task.ErrEvidenceFault)
	}
	deps := Dependencies{RunnerExecutable: meta.RunnerExecutable, Environment: environment}.normalized()
	options := workspaceRuntimeOptions(deps)
	resources := workspaceuse.Borrow(store)
	defer func() { resultErr = errors.Join(resultErr, resources.CloseAfter(resultErr)) }()
	return resources.Reconcile(ctx, request.Workspace.ID, options)
}

func runWorkspaceOperationWorker(parsed runnerargs.Values, deps Dependencies) error {
	deps = deps.withCapturedEnvironment()
	if !parsed.WorkspaceOperation || !parsed.Supervised || !parsed.LifetimeChild {
		return task.ErrInvalidPermit
	}
	root, err := statepath.ResolveRoot(parsed.Root)
	if err != nil {
		return err
	}
	store, err := openStore(root, deps.storeDependencies(), false)
	if err != nil {
		return err
	}
	return workspacecommandworker.Run(parsed, store, deps.Environment)
}

func fillRecordedTaskContext(store *taskdir.Store, td *taskdir.TaskDir, environment []string, result *commandResult) {
	fillRecordedTaskContextForOperation(context.Background(), store, td, environment, result)
}

func fillRecordedTaskContextForOperation(parent context.Context, store *taskdir.Store, td *taskdir.TaskDir, environment []string, result *commandResult) {
	workspaceobservation.Fill(parent, store, td, &result.response, func(ctx context.Context) error {
		return wakeManagedTaskWorkspace(ctx, store, td, environment)
	}, func(cause error) {
		mergeCommandClose(result, func() error { return cause })
	})
}
