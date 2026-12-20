package connectorreceipt

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Attach(ctx context.Context, a commandinput.Values, origin *taskorigin.GatewayOrigin, registry func() predicate.Registry, result controlresponse.Envelope, code int, cause error) (controlresponse.Envelope, int, error) {
	if a.Connector.ExpectedRoot == "" {
		return result, code, cause
	}
	result.Connector = connectorview.Selected(a.Connector.ExpectedRoot, a.Connector.ExpectedProject)
	if taskdir.CreationNotAttempted(cause) || prooferr.DecisionIs(cause, taskdir.ErrOriginClosed) {
		result.Connector.CreationAttempt = "not_attempted"
		if !taskdir.CleanupFault(cause) && prooferr.AllErrorCauses(cause, func(cause error) bool {
			return errors.Is(cause, task.ErrLockBusy) || errors.Is(cause, context.DeadlineExceeded)
		}) {
			code = 3
			result.Failure = &failureview.Failure{Code: "creation_not_attempted", Stage: "task-namespace", NextAction: "retry_later"}
		}
	}
	if result.TaskRecord != "created" && code != 0 {
		return result, code, cause
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, a.Root, registry())
	if err != nil {
		return connectorfailure.Result(result, errors.Join(cause, err))
	}
	features, featureErr := reader.ConnectorFeaturesContext(ctx)
	result.Connector.Features = features
	if featureErr != nil || result.TaskRecord != "created" {
		if err = errors.Join(featureErr, reader.Close()); err != nil {
			return connectorfailure.Result(result, errors.Join(cause, err))
		}
		return result, code, cause
	}
	receipt, readErr := reader.ReadConnectorReceiptContext(ctx, a.TaskID)
	if err = errors.Join(readErr, reader.Close()); err != nil {
		return connectorfailure.Result(result, errors.Join(cause, err))
	}
	if err = connectorrequest.Match(a, origin, *receipt); err != nil {
		return connectorfailure.Result(result, errors.Join(cause, err))
	}
	result.Connector.Receipt = receipt
	result.Connector.Resolution = "existing"
	return result, code, cause
}
