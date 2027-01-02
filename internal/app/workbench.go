package app

import (
	"context"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/app/attachcommand/watch"
	"github.com/hishamkaram/delegation-layer/internal/app/teamselection"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"

	remoteinput "github.com/hishamkaram/delegation-layer/internal/app/workbench/remote"
	scheduleinput "github.com/hishamkaram/delegation-layer/internal/app/workbench/schedule"
	schedulerinput "github.com/hishamkaram/delegation-layer/internal/app/workbench/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/app/workbench/teaminput"

	"github.com/hishamkaram/delegation-layer/internal/app/workbench/restart"

	checkpointargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/checkpoint"
	doctorargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/doctor"
	deviceargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/remote/device"
	commandroute "github.com/hishamkaram/delegation-layer/internal/app/commandparser/route"
	workspaceargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/workspace"
	dispatchpreview "github.com/hishamkaram/delegation-layer/internal/app/workbench/dispatch"
	logpreview "github.com/hishamkaram/delegation-layer/internal/app/workbench/log"
	resultpreview "github.com/hishamkaram/delegation-layer/internal/app/workbench/result"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	waitargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/wait"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecli"
	"github.com/hishamkaram/delegation-layer/internal/app/remoteexit"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/schedulequery"

	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"

	"github.com/hishamkaram/delegation-layer/internal/app/doctor"

	"github.com/hishamkaram/delegation-layer/internal/app/modeldiscovery"

	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	"github.com/hishamkaram/delegation-layer/internal/app/providerview"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
)

// Workbench composes in-process consumers with the same command and lifecycle
// owners as the CLI. It owns no task state and does not render terminal output.
type Workbench struct{ deps Dependencies }

// OperationResult preserves the command's result/exit semantics without a
// serialize/parse bridge. RestartRequired retains, rather than closes, custody
// that the operation owner could not safely release.
type OperationResult struct {
	Response        controlresponse.Envelope
	Remote          *remotecommands.Report
	Code            int
	Err             error
	RestartRequired bool
}

// DispatchPreview preserves requested intent separately from resolved display
// values. Arguments pins the catalog/revision selected by the same resolver
// that admission uses, without granting admission authority.
type DispatchPreview struct {
	Arguments Arguments
	Provider  string
	Auto      bool
	Config    taskrequest.TaskConfig
	// InteractionMode is empty while the provider whose default decides it is
	// still to be picked.
	InteractionMode interactionmode.Mode
	Team            *taskteam.TeamContext
}

func (w *Workbench) previewRegistry() predicate.Registry {
	return w.deps.storeDependencies().registry()
}

func (w *Workbench) previewRemote() remotecommands.Client { return remoteFeature(w.deps) }

func (w *Workbench) ReadPublishedResult(ctx context.Context, a Arguments, limit int64) (resultpreview.ContentPreview, error) {
	return resultpreview.Read(ctx, a.Values, limit, w.previewRegistry, w.previewRemote)
}

func (w *Workbench) ReadLogRange(ctx context.Context, a Arguments) (logrange.Range, error) {
	return logpreview.Read(ctx, a.Values, w.previewRegistry, w.previewRemote)
}

func (w *Workbench) PreviewDispatch(ctx context.Context, a Arguments) (DispatchPreview, error) {
	a.Command = "dispatch"
	if err := a.validate(nil, a.Watch.String()); err != nil {
		return DispatchPreview{}, err
	}
	preview := DispatchPreview{Arguments: a, Provider: a.Provider, Auto: a.Auto, Config: a.Config}
	target := teamselection.Resolve(a.Values, a.teamTarget)

	selected, err := dispatchpreview.Select(ctx, a.Values, target, w.previewRegistry, w.deps.teamSource)
	if err != nil {
		return preview, err
	}
	if selected == nil {
		preview.InteractionMode = w.previewMode(a, preview)
		return preview, nil
	}
	preview.Provider, preview.Auto, preview.Config, preview.Team = selected.Execution.Provider, selected.Execution.Auto, selected.Execution.Config, selected.Context
	preview.InteractionMode = w.previewMode(a, preview)
	pinned := selected.Context.Target.Clone()
	preview.Arguments.teamTarget = &pinned
	expected := selected.Clone()
	preview.Arguments.ExpectedTeamSelection = &expected
	return preview, nil
}

// previewMode names the mode that admission will settle for this new task, or
// none while automatic selection decides it. A remote request always states a
// mode, so the task takes no default there.
func (w *Workbench) previewMode(a Arguments, resolved DispatchPreview) interactionmode.Mode {
	interactive, _, settled := interactionmode.NewTask{
		Interactive: a.Config.Interactive, Omitted: a.InteractionOmitted, NoDefault: commandroute.IsRemoteCommand(a.Values),
		Auto: resolved.Auto, ProviderDefault: w.deps.Catalog.DefaultInteractive(resolved.Provider),
	}.Settle()
	if !settled {
		return ""
	}
	return interactionmode.Of(interactive)
}

func NewWorkbench(deps Dependencies) *Workbench {
	return &Workbench{deps: deps.withCapturedEnvironment().normalized()}
}

func workbenchResult(result commandResult) OperationResult {
	return OperationResult{Response: result.response, Code: result.code, Err: result.err, RestartRequired: restart.Required(result.err)}
}

func workbenchInputFailure(command string, err error) OperationResult {
	return workbenchResult(failed(controlresponse.New(command), err, 2))
}

func (w *Workbench) Dispatch(ctx context.Context, a Arguments) OperationResult {
	a.Command = "dispatch"
	if err := a.validate(nil, a.Watch.String()); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	if commandroute.IsRemoteCommand(a.Values) {
		return w.remote(ctx, a)
	}
	return workbenchResult(dispatchContext(ctx, a, w.deps))
}

func (w *Workbench) Continue(ctx context.Context, a Arguments) OperationResult {
	a.Command = "continue"
	if err := a.validate(nil, a.Watch.String()); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	return workbenchResult(continueTaskContext(ctx, a, w.deps))
}

func (w *Workbench) Inspect(ctx context.Context, a Arguments) OperationResult {
	return w.taskOperation(ctx, a, "status")
}

func (w *Workbench) Collect(ctx context.Context, a Arguments) OperationResult {
	return w.taskOperation(ctx, a, "collect")
}

func (w *Workbench) Cancel(ctx context.Context, a Arguments) OperationResult {
	return w.taskOperation(ctx, a, "cancel")
}

func (w *Workbench) Recheck(a Arguments) OperationResult {
	a.Command = "recheck"
	if err := a.validate([]string{a.TaskID}, a.Watch.String()); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	return workbenchResult(recheck(a, w.deps.storeDependencies()))
}

func (w *Workbench) Events(ctx context.Context, a Arguments) OperationResult {
	return w.taskOperation(ctx, a, "events")
}

func (w *Workbench) Reply(ctx context.Context, a Arguments) OperationResult {
	return w.taskOperation(ctx, a, "reply")
}

func (w *Workbench) Steer(ctx context.Context, a Arguments) OperationResult {
	return w.taskOperation(ctx, a, "steer")
}

// Attached says how a watch ended. Failure is set if it stopped before the task
// provably ended.
type Attached struct {
	Exit    int
	Failure *record.Error
}

// Opening is what a person may do with the task that a watch shows.
type Opening = watch.Opening

// Attach sends the records of one local task until it ends, as the attach
// command does. opened is called before the first record.
func (w *Workbench) Attach(ctx context.Context, a Arguments, opened func(Opening), emit attach.Emit) Attached {
	task := watch.Task{Root: a.Root, ID: a.TaskID, Catalog: w.deps.Catalog, Registry: w.previewRegistry()}
	exit, _, err := task.Run(ctx, attach.Options{All: a.AttachAll}, opened, emit)
	if err == nil {
		return Attached{Exit: exit}
	}
	failure, exit := watch.Describe(a.TaskID, err)
	return Attached{Exit: exit, Failure: failure}
}

func (w *Workbench) Logs(ctx context.Context, a Arguments) OperationResult {
	return w.taskOperation(ctx, a, "logs")
}

func (w *Workbench) taskOperation(ctx context.Context, a Arguments, command string) OperationResult {
	a.Command = command
	if err := a.validate([]string{a.TaskID}, a.Watch.String()); err != nil {
		return workbenchInputFailure(command, err)
	}
	if commandroute.IsRemoteCommand(a.Values) {
		return w.remote(ctx, a)
	}
	switch command {
	case "logs":
		return workbenchResult(logsContext(ctx, a, w.deps.storeDependencies()))
	default:
		return workbenchResult(runCommandContext(ctx, a, w.deps))
	}
}

func (w *Workbench) remote(ctx context.Context, a Arguments) OperationResult {
	ctx, cancel := context.WithTimeout(ctx, remote.DefaultTransferTimeout)
	defer cancel()
	report, err := remotecli.Origin(ctx, a.Values, remoteFeature(w.deps))
	result := workbenchResult(commandResult{err: err, code: remoteexit.Code(a.Command, report, err)})
	result.Remote = &report
	return result
}

// Teams supplies definition input per operation; it never replaces a shared
// process reader or permits an update without the catalog's revision checks.
func (w *Workbench) Teams(ctx context.Context, a Arguments, definition io.Reader) (teamcommand.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, teamcommand.OperationTimeout)
	defer cancel()
	a.Command = "teams"
	deps := w.deps
	input, err := teaminput.Resolve(&a.Values, definition, deps.Input)
	if err != nil {
		return teamcommand.Response{}, err
	}
	deps.Input = input
	return teamcommand.Execute(ctx, a.Values, deps.teamSource(ctx), deps.Input)
}

func (w *Workbench) Schedules(ctx context.Context, a Arguments) OperationResult {
	a.Command = "schedule"
	if err := scheduleinput.Query(a.Values); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	return workbenchResult(commandOutcome(schedulequery.Run(ctx, a.Values, w.deps.storeDependencies().registry)))
}

func (w *Workbench) ScheduleMutation(a Arguments) OperationResult {
	a.Command = "schedule"
	if err := scheduleinput.Mutation(&a.Values); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	return workbenchResult(scheduleCommandWithTeams(a, w.deps))
}

func (w *Workbench) Workspace(ctx context.Context, a Arguments) OperationResult {
	a.Command = "workspace"
	if err := workspaceargs.ValidateTyped(&a.Values); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	return workbenchResult(workspaceCommandContext(ctx, a, w.deps))
}

func (w *Workbench) Checkpoint(ctx context.Context, a Arguments) OperationResult {
	a.Command = "checkpoint"
	if err := checkpointargs.ValidateTyped(&a.Values); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	return workbenchResult(checkpointCommandContext(ctx, a, w.deps))
}

func (w *Workbench) Supervisor(a Arguments) OperationResult {
	a.Command = "supervisor"
	if err := a.validate(nil, a.Watch.String()); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	return workbenchResult(supervisorCommand(a, w.deps))
}

func (w *Workbench) Scheduler(ctx context.Context, a Arguments) OperationResult {
	a.Command = "scheduler"
	if err := schedulerinput.Validate(a.SchedulerAction); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	if err := a.validate(nil, a.Watch.String()); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	return workbenchResult(runSchedulerCommand(ctx, a, w.deps, io.Discard))
}

func (w *Workbench) Wait(ctx context.Context, a Arguments) OperationResult {
	a.Command = "wait"
	if err := waitargs.Validate(a.Values); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	return workbenchResult(waitTasksContext(ctx, a, w.deps.storeDependencies()))
}

func (w *Workbench) Remote(ctx context.Context, a Arguments) OperationResult {
	a.Command = "remote"
	validated, err := remoteinput.Validate(a.Values)
	if err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	a.Values = validated
	return w.remote(ctx, a)
}

func (w *Workbench) Device(ctx context.Context, a Arguments) OperationResult {
	a.Command = "devices"
	validated, err := deviceargs.Validate(a.Values, nil)
	if err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	a.Values = validated
	return w.remote(ctx, a)
}

func (w *Workbench) Providers() providerview.Response {
	return providerview.Response{SchemaVersion: commandoutput.SchemaVersion, Providers: w.deps.Catalog.Descriptions()}
}

func (w *Workbench) Capabilities(providerID string) (capabilityview.Response, error) {
	return capabilityview.Observe(w.deps.Catalog, providerID)
}

func (w *Workbench) Preflight(ctx context.Context, a Arguments) OperationResult {
	a.Command = "preflight"
	if err := a.validate(nil, a.Watch.String()); err != nil {
		return workbenchInputFailure(a.Command, err)
	}
	return workbenchResult(preflightContext(ctx, a, w.deps))
}

// Models is explicit provider discovery, not an automatic form lookup. The
// accompanying operation disposition preserves retained cleanup custody.
func (w *Workbench) Models(a Arguments) (modeldiscovery.Response, OperationResult) {
	a.Command = "models"
	if err := a.validate(nil, a.Watch.String()); err != nil {
		return modeldiscovery.Response{}, workbenchInputFailure(a.Command, err)
	}
	catalog, err := discoverModels(a, w.deps)
	response, code := modeldiscovery.Project(a.Provider, catalog, err)
	return response, workbenchResult(commandResult{code: code, err: err})
}

func (w *Workbench) Doctor(a Arguments) (doctor.Report, int) {
	a.Command = "doctor"
	if err := doctorargs.ValidateTyped(&a.Values); err != nil {
		return doctor.Report{SchemaVersion: commandoutput.SchemaVersion, Command: "doctor", Issues: []doctor.Issue{{Code: "invalid_request", Area: "request", NextStep: err.Error()}}}, 2
	}
	self, err := os.Executable()
	return observeDoctor(a, w.deps, self, err)
}
