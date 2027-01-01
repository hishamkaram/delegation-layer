package workspaceread

import (
	"context"
	"errors"

	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacelist"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/app/nativeread"

	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func Read(ctx context.Context, operation taskread.CatalogOperation, input taskread.CatalogRequest, root string, reader *taskdir.ReadOnlyStore, registry predicate.Registry, view *nativeread.Response) (resultErr error) {
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, root, registry)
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
		return taskfault.ErrIdentityMismatch
	}
	switch operation {
	case taskread.Workspaces:
		result, _, listErr := workspacelist.Run(ctx, commandinput.Values{WorkspaceAfter: input.Cursor, WorkspaceLimit: input.Limit}, store, controlresponse.New("workspace"))
		if listErr != nil {
			return listErr
		}
		items := result.Workspaces
		if items == nil {
			items = []workspacedescription.Description{}
		}
		for index := range items {
			items[index] = catalogDescription(items[index])
		}
		view.Workspaces, view.WorkspaceCursor = &items, result.WorkspaceCursor
		return nil
	case taskread.Workspace:
		return One(ctx, store, input, view)
	case taskread.Checkpoints:
		items, cursor, err := checkpointdescription.ListCheckpoints(ctx, store, input.Cursor, input.Limit)
		view.Checkpoints, view.CheckpointCursor = &items, cursor
		return err
	case taskread.Checkpoint:
		description, err := checkpointdescription.DescribeCheckpoint(ctx, store, input.ID)
		view.Checkpoint = &description
		if err != nil {
			return targetabsence.Checkpoint(ctx, store, input.ID, err)
		}
		return nil
	case taskread.Context, taskread.Teams, taskread.Team, taskread.TeamDefault, taskread.Schedules, taskread.Schedule, taskread.ScheduleHealth, taskread.SchedulePolicy, taskread.ScheduleHistory, taskread.ScheduleExecution:
		return taskread.Failure(taskread.InvalidRequest, "workspace", errors.New("unsupported workspace read"))
	default:
		return taskread.Failure(taskread.InvalidRequest, "workspace", errors.New("unsupported workspace read"))
	}
}

func One(ctx context.Context, store *taskdir.Store, input taskread.CatalogRequest, view *nativeread.Response) (resultErr error) {
	// Every description is a report, an operation's included: settling or
	// qualifying an operation belongs to the acting workspace commands.
	resource, err := workspaceresource.LoadResourceReport(ctx, store, input.ID)
	if err != nil {
		return targetabsence.Workspace(ctx, store, input.ID, err)
	}
	defer func() { resultErr = errors.Join(resultErr, resource.Close()) }()
	description, err := workspacedescription.Describe(ctx, resource)
	if err != nil {
		return err
	}
	if input.OperationID != "" {
		if err = workspacedescription.DescribeOperationReport(ctx, store, resource, input.OperationID, &description); err != nil {
			return targetabsence.Operation(ctx, store, input.OperationID, err)
		}
	}
	description = catalogDescription(description)
	view.Workspace = &description
	return nil
}

// catalogDescription keeps the fields of the closed native-read contract.
// Installed Gateways reject the whole reply when a workspace has another one.
func catalogDescription(description workspacedescription.Description) workspacedescription.Description {
	description.HeldByTaskID = ""
	return description
}
