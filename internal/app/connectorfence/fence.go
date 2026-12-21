package connectorfence

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/namespacerefusal"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Run(ctx context.Context, a commandinput.Values, origin *taskorigin.GatewayOrigin, store *taskdir.Store, response controlresponse.Envelope) (result controlresponse.Envelope, exitCode int, resultErr error) {
	guard, err := store.BorrowConnectorControlSelectionContext(ctx, a.Connector.ExpectedRoot, a.Connector.ExpectedProject, a.Connector.ExpectedProjectSHA256)
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, guard.Validate(ctx))
		connectorfailure.Scrub(&result, exitCode, resultErr)
	}()
	var resolved namespacerefusal.NamespaceResolution
	if a.Connector.FenceUnattributedPartial {
		resolved, err = store.FencePartialTaskContext(ctx, a.TaskID, taskdir.PartialFenceSelection{OperatorUnattributed: true, ExpectedSpecSHA256: a.Connector.ExpectedSpecSHA256})
	} else {
		resolved, err = store.FenceTaskNamespaceContext(ctx, a.TaskID, origin)
		if err == nil && resolved.Resolution == "existing" {
			resolved, err = Attributed(ctx, a, origin, store)
		}
	}
	response.Connector.Resolution = resolved.Resolution
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	return response, 0, nil
}

func Attributed(ctx context.Context, a commandinput.Values, origin *taskorigin.GatewayOrigin, store *taskdir.Store) (namespacerefusal.NamespaceResolution, error) {
	_, identity, err := store.BorrowConnectorTaskMutationContext(ctx, a.TaskID, connectorrequest.Selection(a, origin))
	if task.RecordAbsent(err) {
		return namespacerefusal.NamespaceResolution{Resolution: "unresolved"}, nil
	}
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return namespacerefusal.NamespaceResolution{Resolution: "unresolved"}, err
	}
	if err != nil {
		return namespacerefusal.NamespaceResolution{Resolution: "existing"}, err
	}
	return store.FencePartialTaskContext(ctx, a.TaskID, taskdir.PartialFenceSelection{Frozen: identity, ExpectedSpecSHA256: a.Connector.ExpectedSpecSHA256})
}
