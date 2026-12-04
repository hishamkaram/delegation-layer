package app

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/task"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
	"github.com/hishamkaram/delegation-layer/internal/workspace"
	workspacescore "github.com/hishamkaram/delegation-layer/internal/workspaces"
)

type NativeReadArguments struct {
	Operation    string
	RequestFile  string
	ExpectedRoot string
}

func nativeReadSpec() commandSpec {
	return withFlags(commandSpec{Name: "native-read", Summary: "Read the closed Native configuration and evidence inventory", Children: []commandSpec{
		leaf("context", "Read selected root and optional project context", ""),
		leaf("workspaces", "Read managed workspace summaries", ""), leaf("workspace", "Read one committed workspace description", ""),
		leaf("checkpoints", "Read committed checkpoint summaries", ""), leaf("checkpoint", "Read one committed checkpoint description", ""),
		leaf("teams", "Read scoped Team summaries", ""), leaf("team", "Read one scoped Team", ""), leaf("team-default", "Read the selected project's Team default", ""),
		leaf("schedules", "Read schedule summaries", ""), leaf("schedule", "Read one schedule definition", ""), leaf("schedule-health", "Read schedule health", ""), leaf("schedule-policy", "Read schedule quota policy", ""), leaf("schedule-history", "Read bounded schedule history", ""), leaf("schedule-execution", "Read occurrence and passive task evidence", ""),
	}}, registerNativeReadFlags)
}

func registerNativeReadFlags(fs *flag.FlagSet, a *Arguments) {
	fs.StringVar(&a.Root, "root", "", "selected absolute Native state root")
	fs.BoolVar(&a.JSON, "json", false, "emit versioned JSON")
	fs.StringVar(&a.NativeRead.ExpectedRoot, "expected-root", "", "expected selected Native root guard")
	fs.StringVar(&a.NativeRead.RequestFile, "request", "", "strict Native read request JSON file or - for stdin")
	fs.DurationVar(&a.Connector.ControlTimeout, "control-timeout", defaultConnectorControlTimeout, "finite Native read deadline")
}

func validateNativeReadArguments(a Arguments, positional []string) error {
	if err := task.ValidateSHA256(a.NativeRead.ExpectedRoot); err != nil {
		return err
	}
	if err := validateNoPositional("native-read", positional); err != nil {
		return err
	}
	if err := a.validatePaths(); err != nil {
		return err
	}
	path := a.NativeRead.RequestFile
	if path == "" || (path != "-" && !filepath.IsAbs(path)) {
		return errors.New("native-read requires --request ABS or -")
	}
	if a.Connector.ControlTimeout <= 0 || a.Connector.ControlTimeout > defaultConnectorControlTimeout {
		return errors.New("native-read control timeout must be positive and at most 30s")
	}
	return nil
}

func nativeReadCommandContext(ctx context.Context, a Arguments, deps Dependencies) (result commandResult) {
	response := newResponse("native-read")
	ctx, cancel := context.WithTimeout(ctx, a.Connector.ControlTimeout)
	defer cancel()
	var input taskread.CatalogRequest
	if err := readConnectorJSON(ctx, a.NativeRead.RequestFile, deps.Input, &input); err != nil {
		return nativeReadFailure(response, taskread.Failure(taskread.InvalidRequest, "request", err))
	}
	operation := taskread.CatalogOperation(a.NativeRead.Operation)
	input, err := taskread.NormalizeCatalogRequest(operation, input)
	if err != nil {
		return nativeReadFailure(response, taskread.Failure(taskread.InvalidRequest, "request", err))
	}
	root, err := tasklifecycle.ResolveRoot(a.Root)
	if err != nil {
		return nativeReadFailure(response, taskread.Classify("root", err))
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, deps.storeDependencies().registry())
	if err != nil {
		return nativeReadFailure(response, taskread.Classify("root", err))
	}
	defer func() { closeNativeReadResult(&result, reader.Close) }()
	guard, err := reader.BorrowNativeReadContext(ctx, a.NativeRead.ExpectedRoot)
	if err != nil {
		return nativeReadFailure(response, taskread.Classify("guard", err))
	}
	defer func() {
		if guardErr := guard.Validate(ctx); guardErr != nil {
			result.response.NativeRead = nil
			result = nativeReadFailure(result.response, errors.Join(result.err, taskread.Classify("guard", guardErr)))
		}
	}()
	view := &NativeReadResponse{Version: 1, Operation: operation, RootToken: a.NativeRead.ExpectedRoot}
	response.RootID, response.NativeRead = reader.RootID(), view
	if err = readNativeCatalog(ctx, operation, input, root, reader, deps, view); err != nil {
		response.NativeRead = nil
		return nativeReadFailure(response, err)
	}
	view.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return commandResult{response: response}
}

func readNativeCatalog(ctx context.Context, operation taskread.CatalogOperation, input taskread.CatalogRequest, root string, reader *taskdir.ReadOnlyStore, deps Dependencies, view *NativeReadResponse) error {
	switch operation {
	case taskread.Context:
		if !utf8.ValidString(input.Cwd) {
			observed, err := reader.InspectDevicePathConnectorContext(ctx, input.Cwd)
			view.Context = &observed
			return err
		}
		observed, err := reader.InspectConnectorContext(ctx, input.Cwd)
		view.Context = &observed
		return err
	case taskread.Teams, taskread.Team, taskread.TeamDefault:
		return readNativeTeams(ctx, operation, input, deps, view)
	case taskread.Schedules, taskread.Schedule, taskread.ScheduleHealth, taskread.SchedulePolicy, taskread.ScheduleHistory, taskread.ScheduleExecution:
		return readNativeSchedules(ctx, operation, input, root, reader, view)
	case taskread.Workspaces, taskread.Workspace, taskread.Checkpoints, taskread.Checkpoint:
		return readNativeWorkspaces(ctx, operation, input, root, reader, deps, view)
	default:
		return taskread.Failure(taskread.InvalidRequest, "operation", errors.New("unsupported Native read"))
	}
}

func readNativeTeams(ctx context.Context, operation taskread.CatalogOperation, input taskread.CatalogRequest, deps Dependencies, view *NativeReadResponse) error {
	a := Arguments{Command: "teams", Cwd: input.Cwd, ProjectRoot: input.ProjectRoot, TeamID: input.TeamID, TeamScope: input.Scope, TeamAfter: input.Cursor, TeamLimit: input.Limit}
	switch operation {
	case taskread.Teams:
		a.TeamAction = "list"
	case taskread.Team:
		a.TeamAction = "show"
	case taskread.TeamDefault:
		a.TeamAction, a.TeamDefaultAction = "default", "show"
	case taskread.Context, taskread.Workspaces, taskread.Workspace, taskread.Checkpoints, taskread.Checkpoint, taskread.Schedules, taskread.Schedule, taskread.ScheduleHealth, taskread.SchedulePolicy, taskread.ScheduleHistory, taskread.ScheduleExecution:
		return taskread.Failure(taskread.InvalidRequest, "teams", errors.New("unsupported Team read"))
	default:
		return taskread.Failure(taskread.InvalidRequest, "teams", errors.New("unsupported Team read"))
	}
	value, err := teamsCommand(ctx, a, deps)
	if err != nil {
		return err
	}
	switch operation {
	case taskread.Teams:
		view.Teams, view.TeamCursor = &value, value.NextCursor
	case taskread.Team:
		view.Team = &value
	case taskread.TeamDefault:
		view.TeamDefault = &value
	case taskread.Context, taskread.Workspaces, taskread.Workspace, taskread.Checkpoints, taskread.Checkpoint, taskread.Schedules, taskread.Schedule, taskread.ScheduleHealth, taskread.SchedulePolicy, taskread.ScheduleHistory, taskread.ScheduleExecution:
		return task.ErrInvariantFault
	}
	return nil
}

func readNativeSchedules(ctx context.Context, operation taskread.CatalogOperation, input taskread.CatalogRequest, root string, reader *taskdir.ReadOnlyStore, view *NativeReadResponse) (resultErr error) {
	a := Arguments{Command: "schedule", Root: root, ScheduleID: input.ID, ScheduleLimit: input.Limit, ScheduleAfter: input.Cursor}
	switch operation {
	case taskread.Schedules:
		a.ScheduleAction = "list"
	case taskread.Schedule:
		a.ScheduleAction = "show"
	case taskread.ScheduleHealth:
		a.ScheduleAction = "health"
	case taskread.SchedulePolicy:
		a.ScheduleAction, a.SchedulePolicyOperation = "policy", "get"
	case taskread.ScheduleHistory:
		a.ScheduleAction, a.ScheduleBefore = "history", input.Cursor
	case taskread.ScheduleExecution:
		a.ScheduleAction, a.TaskID = "execution", input.ID
	case taskread.Context, taskread.Workspaces, taskread.Workspace, taskread.Checkpoints, taskread.Checkpoint, taskread.Teams, taskread.Team, taskread.TeamDefault:
		return taskread.Failure(taskread.InvalidRequest, "schedule", errors.New("unsupported schedule read"))
	default:
		return taskread.Failure(taskread.InvalidRequest, "schedule", errors.New("unsupported schedule read"))
	}
	store, err := scheduler.OpenReadOnly(ctx, reader)
	if err != nil {
		return schedulerOpenReadFailure(err)
	}
	defer func() { resultErr = schedulerQueryReadFailure(resultErr, store.Close()) }()
	result := executeScheduleQuery(ctx, store, reader, a, newResponse("schedule"))
	if result.err != nil {
		return result.err
	}
	r := result.response
	view.Schedules, view.Schedule, view.ScheduleCursor = r.Schedules, r.Schedule, r.ScheduleCursor
	view.ScheduleHealth, view.SchedulePolicy, view.ScheduleHistory, view.ScheduleExecution = r.ScheduleHealth, r.SchedulePolicy, r.ScheduleHistory, r.ScheduleExecution
	return nil
}

// Only store-open failures describe database compatibility. The scheduler
// classifies every joined cause; unknown faults cannot borrow an absence finding.
func schedulerOpenReadFailure(err error) error {
	if err == nil {
		return nil
	}
	failure := taskread.Classify("scheduler", err)
	switch scheduler.CompatibilityOf(err) {
	case scheduler.CompatibilityAbsent:
		failure.ReasonCode = "scheduler_not_initialized"
	case scheduler.CompatibilityMigrationRequired:
		failure.ReasonCode = "scheduler_migration_required"
	case scheduler.CompatibilityNewerSchema:
		failure.ReasonCode = "scheduler_newer_schema"
	case scheduler.CompatibilityIncompatible:
		failure.ReasonCode = "scheduler_incompatible"
	case scheduler.CompatibilityCompatible, scheduler.CompatibilityObservationIncomplete:
		failure.ReasonCode = "scheduler_observation_incomplete"
		if failure.Code == taskread.ControlBusy {
			failure.ReasonCode = "scheduler_busy"
		}
	}
	return failure
}

// Once the store opened, absence names a record, not scheduler initialization.
// A close fault keeps the combined observation incomplete even if lookup failed.
func schedulerQueryReadFailure(queryErr, closeErr error) error {
	cause := errors.Join(queryErr, closeErr)
	if cause == nil {
		return nil
	}
	failure := taskread.Classify("scheduler", cause)
	failure.ReasonCode = "scheduler_observation_incomplete"
	if closeErr == nil {
		if task.AllErrorCauses(queryErr, func(err error) bool { return errors.Is(err, os.ErrNotExist) }) {
			failure.ReasonCode = "scheduler_record_not_found"
		} else if failure.Code == taskread.ControlBusy {
			failure.ReasonCode = "scheduler_busy"
		}
	}
	return failure
}

func readNativeWorkspaces(ctx context.Context, operation taskread.CatalogOperation, input taskread.CatalogRequest, root string, reader *taskdir.ReadOnlyStore, deps Dependencies, view *NativeReadResponse) (resultErr error) {
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, root, deps.storeDependencies().registry())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		return err
	}
	opened, err := store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !opened.Equal(pin) {
		return task.ErrIdentityMismatch
	}
	switch operation {
	case taskread.Workspaces:
		result := listManagedWorkspacesContext(ctx, Arguments{WorkspaceAfter: input.Cursor, WorkspaceLimit: input.Limit}, store, newResponse("workspace"))
		if result.err != nil {
			return result.err
		}
		items := result.response.Workspaces
		if items == nil {
			items = []WorkspaceResponse{}
		}
		view.Workspaces, view.WorkspaceCursor = &items, result.response.WorkspaceCursor
		return nil
	case taskread.Workspace:
		return readNativeWorkspace(ctx, store, input, view)
	case taskread.Checkpoints:
		items, cursor, err := workspacescore.ListCheckpoints(ctx, store, input.Cursor, input.Limit)
		view.Checkpoints, view.CheckpointCursor = &items, cursor
		return err
	case taskread.Checkpoint:
		description, err := workspacescore.DescribeCheckpoint(ctx, store, input.ID)
		view.Checkpoint = &description
		return err
	case taskread.Context, taskread.Teams, taskread.Team, taskread.TeamDefault, taskread.Schedules, taskread.Schedule, taskread.ScheduleHealth, taskread.SchedulePolicy, taskread.ScheduleHistory, taskread.ScheduleExecution:
		return taskread.Failure(taskread.InvalidRequest, "workspace", errors.New("unsupported workspace read"))
	default:
		return taskread.Failure(taskread.InvalidRequest, "workspace", errors.New("unsupported workspace read"))
	}
}

func readNativeWorkspace(ctx context.Context, store *taskdir.Store, input taskread.CatalogRequest, view *NativeReadResponse) (resultErr error) {
	resource, err := workspace.LoadResource(ctx, store, input.ID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, resource.Close()) }()
	description, err := workspacescore.Describe(ctx, resource)
	if err != nil {
		return err
	}
	if input.OperationID != "" {
		if err = workspacescore.DescribeOperation(ctx, store, resource, input.OperationID, &description); err != nil {
			return err
		}
	}
	view.Workspace = &description
	return nil
}
