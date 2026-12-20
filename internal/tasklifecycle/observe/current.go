package observe

import (
	"context"
	"os"
	"time"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/outputactivity"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentoffer"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentqueue"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"
)

// CurrentTaskReader grants only existing-record reads. Taskdir remains the sole
// authority for validating records and native closure; observation owns no state.
type CurrentTaskReader interface {
	readiness.PassiveTaskReader
	currentoffer.Reader
	ReadTaskReadRecords(context.Context, string) (taskfacts.TaskReadRecords, error)
	ReadTaskOutputActivity(context.Context, string) (*outputactivity.OutputActivity, error)
	ReadTaskInteractionState(context.Context, string) (*taskinteraction.InteractionState, error)
	ReadConnectorExecutionClosureContext(context.Context, string) (executionclosure.ConnectorExecutionClosureObservation, error)
}

// ObserveCurrentTaskContext never calls StatusContext, recovery, collection,
// durable receipt creation, stop updates, or any task process control method.
func ObserveCurrentTaskContext(ctx context.Context, reader CurrentTaskReader, queue currentqueue.CurrentQueueReader, catalog commonprovider.Catalog, id string) (result currentview.CurrentTaskObservation, resultErr error) {
	if ctx == nil {
		return result, context.Canceled
	}
	facts, passive, err := readiness.ReadPassiveTaskObservation(ctx, reader, id)
	if err != nil {
		return result, err
	}
	if !facts.Exists {
		return result, os.ErrNotExist
	}
	result = currentview.Stored(facts, passive)
	result.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	records, err := reader.ReadTaskReadRecords(ctx, id)
	if err != nil {
		return result, err
	}
	if err = readCurrentTaskDetails(ctx, reader, records, &result); err != nil {
		return result, err
	}
	result.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if facts.Submission != nil && result.Closure.State != "closed" {
		if queue == nil {
			return result, currentqueue.ErrCurrentSupervisorUnavailable
		}
		observed, observeErr := currentqueue.Read(ctx, queue, records, facts.Receipt)
		if observeErr != nil {
			return result, observeErr
		}
		view := queueview.DescribeSupervisor(observed)
		result.ObserveQueue(view, time.Now().UTC().Format(time.RFC3339Nano))
	}
	result.Continuation, err = currentoffer.Read(ctx, reader, records, facts, catalog)
	if err != nil {
		return result, err
	}
	result.ObserveAttention()
	result.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return result, ctx.Err()
}

func readCurrentTaskDetails(ctx context.Context, reader CurrentTaskReader, records taskfacts.TaskReadRecords, result *currentview.CurrentTaskObservation) error {
	id := records.Request.TaskID
	result.ObserveExecution(records)
	activity, err := reader.ReadTaskOutputActivity(ctx, id)
	if err != nil {
		return err
	}
	result.ObserveActivity(activity)
	result.Interaction, err = reader.ReadTaskInteractionState(ctx, id)
	if err != nil {
		return err
	}
	closure, err := reader.ReadConnectorExecutionClosureContext(ctx, id)
	if err != nil {
		return err
	}
	result.ObserveClosure(closure)
	return nil
}
