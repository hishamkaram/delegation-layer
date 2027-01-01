package checkpointcommand

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/checkpointview"
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceuse"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
	workspacebinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	workspacecheckpoint "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint"
	checkpointremoval "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/removal"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	"github.com/hishamkaram/delegation-layer/internal/config"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

type OpenStore func(ctx context.Context, root string, create bool) (*taskdir.Store, error)

// Run may initialize the state root only after validating an ordinary creation target.
func Run(ctx context.Context, a commandinput.Values, open OpenStore, options workspacesubmission.OperationOptions) (result Result) {
	response := controlresponse.New("checkpoint")
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return checkpointFault(response, nil, err)
	}
	ordinary := a.CheckpointAction == checkpointCreateAction && a.WorkspaceID == ""
	var selection workspace.CheckpointSelection
	if ordinary {
		if selection, err = ordinaryCheckpointSelection(root, a.Cwd); err != nil {
			return failure(response, err, 2)
		}
	}
	if a.CheckpointAction == checkpointCreateAction || a.CheckpointAction == checkpointRemoveAction {
		if err = options.ValidateGitEnvironment(); err != nil {
			return failure(response, err, 2)
		}
	}
	budget, err := workspacedispatch.ParseBudget(a.CheckpointBudget)
	if err != nil {
		return failure(response, err, 2)
	}
	store, err := open(ctx, root, ordinary)
	if err != nil {
		return checkpointFault(response, nil, err)
	}
	resources := workspaceuse.Own(store)
	defer func() { mergeCheckpointClose(&result, func() error { return resources.CloseAfter(result.Err) }) }()
	response.RootID = store.RootID
	if a.CheckpointAction == "list" {
		return listCheckpointsContext(ctx, a, store, response)
	}
	switch {
	case a.CheckpointAction == "status":
		return watchCheckpoint(ctx, a, store, options, response)
	case a.CheckpointAction == checkpointRemoveAction:
		return removeCheckpoint(ctx, a.CheckpointID, store, options, budget, response)
	case ordinary:
		return createOrdinaryCheckpoint(ctx, selection, store, options, budget, response)
	default:
		return createManagedCheckpoint(ctx, a.WorkspaceID, store, options, resources, budget, response)
	}
}

// ordinaryCheckpointSelection canonicalizes cwd through the configuration
// owner, then pins it; a path inside a managed workspace is refused there.
func ordinaryCheckpointSelection(root, cwd string) (workspace.CheckpointSelection, error) {
	_, canonical, err := config.ValidateDirectories(root, cwd)
	if err != nil {
		return workspace.CheckpointSelection{}, err
	}
	return workspacebinding.OrdinaryCheckpointSelection(canonical)
}

// mergeCheckpointClose keeps the shared close-fault policy and makes the
// failed response's guidance match its exit.
func mergeCheckpointClose(result *Result, closeFn func() error) {
	if err := closeFn(); err != nil {
		result.Err = commandfailure.Close(&result.Response, result.Err, err)
		result.Code = 1
	}
	if result.Code != 1 {
		return
	}
	if result.Response.Checkpoint == nil {
		result.Response.Checkpoint = &checkpointview.Response{}
	}
	result.Response.Checkpoint.NextAction = StopAndReport
}

func createOrdinaryCheckpoint(parent context.Context, selection workspace.CheckpointSelection, store *taskdir.Store, options workspacesubmission.OperationOptions, budget time.Duration, response controlresponse.Envelope) Result {
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	ack, err := workspacecheckpoint.BeginOrdinaryCheckpoint(ctx, store, options, selection, budget)
	return observeCheckpointCreation(ctx, store, options, ack, err, response)
}

// createManagedCheckpoint creates under the workspace's use owner. A busy
// owner is an unauthorized refusal: the Lead retries after the current use
// closes; an active parent never waits for itself or bypasses through --cwd.
func createManagedCheckpoint(parent context.Context, workspaceID string, store *taskdir.Store, options workspacesubmission.OperationOptions, resources *workspaceuse.Resources, budget time.Duration, response controlresponse.Envelope) (result Result) {
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	resource, err := resources.Load(ctx, workspaceID)
	if err != nil {
		return checkpointFault(response, nil, targetabsence.Workspace(ctx, store, workspaceID, err))
	}
	busy, err := resources.TryAcquire(ctx)
	if busy {
		return observeCheckpointCreation(ctx, store, options, workspaceacknowledgement.ActionAcknowledgement{}, workspace.ErrBusy, response)
	}
	if err != nil {
		return checkpointFault(response, nil, err)
	}
	ack, err := workspacecheckpoint.BeginManagedCheckpoint(ctx, store, resource, options, budget)
	return observeCheckpointCreation(ctx, store, options, ack, err, response)
}

// observeCheckpointCreation projects the acknowledgement. Only a creation
// Begin reported complete is observed, so its qualified receipt chooses the
// exit; an accepted pending creation is watched through status.
func observeCheckpointCreation(ctx context.Context, store *taskdir.Store, options workspacesubmission.OperationOptions, ack workspaceacknowledgement.ActionAcknowledgement, actionErr error, response controlresponse.Envelope) Result {
	checkpoint, result, done := checkpointAcknowledgement(response, checkpointCreateAction, "", ack, actionErr)
	if done {
		return result
	}
	description, err := workspacecheckpoint.ObserveCheckpoint(ctx, store, options, checkpoint.ID)
	return checkpointDescriptionResult(response, checkpoint, description, err, true)
}

// removeCheckpoint begins or reuses the registered removal attempt. When Begin
// reports that attempt complete, exactly that attempt is observed once.
func removeCheckpoint(parent context.Context, checkpointID string, store *taskdir.Store, options workspacesubmission.OperationOptions, budget time.Duration, response controlresponse.Envelope) Result {
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	ack, err := checkpointremoval.BeginCheckpointRemoval(ctx, store, options, checkpointID, budget)
	err = targetabsence.Checkpoint(ctx, store, checkpointID, err)
	checkpoint, result, done := checkpointAcknowledgement(response, checkpointRemoveAction, checkpointID, ack, err)
	if done {
		return result
	}
	current, selected, err := checkpointremoval.ObserveCheckpointRemoval(ctx, store, options, checkpointID, checkpoint.OperationID)
	return checkpointRemovalResult(response, checkpoint, checkpointID, current, selected, err)
}

// watchCheckpoint repeats the same observer and selector until a settled or
// failed result or the finite watch ends. It never begins an action; each
// observation owns its own control deadline, so watch expiry cannot cancel or
// renew accepted helper work. The latest observation is the result.
func watchCheckpoint(parent context.Context, a commandinput.Values, store *taskdir.Store, options workspacesubmission.OperationOptions, response controlresponse.Envelope) Result {
	ctx, cancel := context.WithTimeout(parent, a.Watch)
	defer cancel()
	for {
		result := observeCheckpointOnce(ctx, a, store, options, response)
		if a.Watch == 0 || result.Code != 3 {
			return result
		}
		if workspaceadmission.WaitObservation(ctx) != nil {
			return result
		}
	}
}

func observeCheckpointOnce(ctx context.Context, a commandinput.Values, store *taskdir.Store, options workspacesubmission.OperationOptions, response controlresponse.Envelope) Result {
	if a.CheckpointOperationID == "" {
		description, err := workspacecheckpoint.ObserveCheckpoint(ctx, store, options, a.CheckpointID)
		err = targetabsence.Checkpoint(ctx, store, a.CheckpointID, err)
		return checkpointDescriptionResult(response, &checkpointview.Response{}, description, err, false)
	}
	current, selected, err := checkpointremoval.ObserveCheckpointRemoval(ctx, store, options, a.CheckpointID, a.CheckpointOperationID)
	err = targetabsence.Checkpoint(ctx, store, a.CheckpointID, err)
	err = targetabsence.Operation(ctx, store, a.CheckpointOperationID, err)
	return checkpointRemovalResult(response, &checkpointview.Response{}, a.CheckpointID, current, selected, err)
}

// listCheckpoints returns one metadata page. It performs no Git, bootstrap,
// submission, intent, fencing or recovery; entries may be pending or
// unavailable without changing the command's success.
func listCheckpointsContext(parent context.Context, a commandinput.Values, store *taskdir.Store, response controlresponse.Envelope) Result {
	ctx, cancel := context.WithTimeout(parent, workspace.DefaultBudget)
	defer cancel()
	page, cursor, err := checkpointdescription.ListCheckpoints(ctx, store, a.CheckpointAfter, a.CheckpointLimit)
	if err != nil {
		return checkpointFault(response, nil, err)
	}
	response.Checkpoints, response.CheckpointCursor = &page, cursor
	return Result{Response: response}
}
