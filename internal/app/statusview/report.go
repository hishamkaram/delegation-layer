package statusview

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/supervisorwait"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Pruned reports a retired task with the archival synopsis from
// its retirement record only. It never reconstructs an outcome or liveness:
// the response keeps the unknown defaults for both.
func Pruned(ctx context.Context, store *taskdir.Store, id string, fact error) (controlresponse.Envelope, int, error) {
	response := controlresponse.New("status")
	response.RootID, response.TaskID = store.RootID, id
	record, err := store.ReadTaskRetirementContext(ctx, id)
	if err != nil {
		return commandfailure.Result(response, errors.Join(fact, err), 1)
	}
	if record != nil {
		response.History = "pruned"
		response.Retirement = &controlresponse.Retirement{ClosureKind: record.ClosureKind, Publication: string(record.Publication), ClosedAt: record.ClosedAt, RetiredAt: record.RetiredAt}
	}
	return commandfailure.Result(response, fact, 1)
}

func Observation(response controlresponse.Envelope, err error) (controlresponse.Envelope, int, error) {
	if err != nil && !supervisorwait.UncertainOnly(err) {
		return commandfailure.Result(response, err, 1)
	}
	return response, 0, err
}
