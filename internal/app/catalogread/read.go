package catalogread

import (
	"context"
	"errors"
	"io"
	"time"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/nativeview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleread"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/teamread"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceread"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/nativeread"

	"github.com/hishamkaram/delegation-layer/internal/app/controlinput"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

type Runtime struct {
	Input      io.Reader
	Registry   func() predicate.Registry
	TeamSource func(context.Context) teamcatalog.Source
}

func (r Runtime) Read(ctx context.Context, a commandinput.Values) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("native-read")
	ctx, cancel := context.WithTimeout(ctx, a.Connector.ControlTimeout)
	defer cancel()
	var input taskread.CatalogRequest
	if err := controlinput.ReadJSON(ctx, a.NativeRead.RequestFile, r.Input, &input); err != nil {
		return nativeview.Failure(response, taskread.Failure(taskread.InvalidRequest, "request", err))
	}
	operation := taskread.CatalogOperation(a.NativeRead.Operation)
	input, err := taskread.NormalizeCatalogRequest(operation, input)
	if err != nil {
		return nativeview.Failure(response, taskread.Failure(taskread.InvalidRequest, "request", err))
	}
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return nativeview.Failure(response, taskread.Classify("root", err))
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, r.Registry())
	if err != nil {
		return nativeview.Failure(response, taskread.Classify("root", err))
	}
	defer func() {
		result, exitCode, resultErr = nativeview.AfterClose(result, exitCode, resultErr, reader.Close())
	}()
	guard, err := reader.BorrowNativeReadContext(ctx, a.NativeRead.ExpectedRoot)
	if err != nil {
		return nativeview.Failure(response, taskread.Classify("guard", err))
	}
	defer func() {
		if guardErr := guard.Validate(ctx); guardErr != nil {
			result.NativeRead = nil
			result, exitCode, resultErr = nativeview.Failure(result, errors.Join(resultErr, taskread.Classify("guard", guardErr)))
		}
	}()
	view := &nativeread.Response{Version: 1, Operation: operation, RootToken: a.NativeRead.ExpectedRoot}
	response.RootID, response.NativeRead = reader.RootID(), view
	if err = r.catalog(ctx, operation, input, root, reader, view); err != nil {
		response.NativeRead = nil
		return nativeview.Failure(response, err)
	}
	view.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return response, 0, nil
}

func (r Runtime) catalog(ctx context.Context, operation taskread.CatalogOperation, input taskread.CatalogRequest, root string, reader *taskdir.ReadOnlyStore, view *nativeread.Response) error {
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
		return teamread.Read(ctx, operation, input, r.TeamSource, r.Input, view)
	case taskread.Schedules, taskread.Schedule, taskread.ScheduleHealth, taskread.SchedulePolicy, taskread.ScheduleHistory, taskread.ScheduleExecution:
		return scheduleread.Read(ctx, operation, input, root, reader, view)
	case taskread.Workspaces, taskread.Workspace, taskread.Checkpoints, taskread.Checkpoint:
		return workspaceread.Read(ctx, operation, input, root, reader, r.Registry(), view)
	default:
		return taskread.Failure(taskread.InvalidRequest, "operation", errors.New("unsupported Native read"))
	}
}
