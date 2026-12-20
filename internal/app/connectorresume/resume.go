package connectorresume

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

type Runtime struct {
	Creation func() taskcreation.CreationOptions
	Registry func() predicate.Registry
}

func (runtime Runtime) Resume(ctx context.Context, a commandinput.Values, origin *taskorigin.GatewayOrigin, store *taskdir.Store, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	td, err := store.OpenTask(a.TaskID)
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	// Validate complete prepared bytes BEFORE entering the existing recovery owner;
	// ExistingOnly also forbids fallback if records disappear before its re-read.
	request, meta, _, _, err := td.PreparedIdentity()
	if err != nil {
		return connectorfailure.Result(response, prooferr.JoinOutcome(td.ProvePreparedRefusal(err), td.Close()))
	}
	if request.ConnectorContext == nil || !connectorrequest.WorkspaceMatches(a, request.ConnectorContext.WorkspaceConstraint) {
		return connectorfailure.Result(response, prooferr.JoinOutcome(td.ProvePreparedConflict(task.ErrRequestConflict), td.Close()))
	}
	if _, _, err = store.BorrowConnectorTaskMutationContext(ctx, a.TaskID, connectorrequest.Selection(a, origin)); err != nil {
		return connectorfailure.Result(response, prooferr.JoinOutcome(err, td.Close()))
	}
	if err = td.RequireTaskLaunchPermissionContext(ctx); err != nil {
		return connectorfailure.Result(response, errors.Join(err, td.Close()))
	}
	creation := runtime.Creation()
	observed := existingtask.DispatchExistingContext(ctx, existingtask.ExistingTaskOptions{ExistingOnly: true, Creation: creation, Selection: configuration.AdmissionSelection{Runner: meta.RunnerExecutable, RunnerOwnership: meta.RunnerOwnership, ConfigPath: meta.SupervisorConfig.ConfigPath}, RequestedBudget: request.RequestedConfig.Budget}, store, td, *request)
	result, code, cause := dispatchview.Result(dispatchresult.DispatchResult{Root: store.Root, RootID: store.RootID, TaskID: a.TaskID, Provider: request.Provider, Record: dispatchresult.RecordCreated, Existing: &observed})
	result.Command = "resolve"
	result.Connector = response.Connector
	result, code, cause = connectorreceipt.Attach(ctx, a, origin, runtime.Registry, result, code, cause)
	result.Connector.Resolution = "existing"
	return result, code, cause
}
