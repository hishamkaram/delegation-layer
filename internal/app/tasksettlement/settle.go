package tasksettlement

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/settlementview"
	"github.com/hishamkaram/delegation-layer/internal/app/tasksettlement/queueproof"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/settlementnative"
)

var _ settlementnative.OperatorDispositionNative = processwatch.NativeObservation{}

type Runtime struct {
	Options func() pueue.Options
	Lookup  func() installation.ExecutableLookup
}

// Locked settles an opened task under the existing supervisor bootstrap lock.
func (runtime Runtime) Locked(ctx context.Context, a commandinput.Values, store *taskdir.Store, td *taskdir.TaskDir) (response *settlementview.Response, resultErr error) {
	// A task retired after it was opened is the public task_pruned fact.
	defer func() { resultErr = tasktarget.Classify(ctx, store, td.TaskID, resultErr) }()
	options := runtime.Options()

	if a.SettlementConfirm != "" {
		_, readErr := td.ReadOperatorDispositionContext(ctx)
		if readErr == nil {
			winner, confirmErr := td.ConfirmOperatorDispositionContext(ctx, taskdisposition.OperatorDispositionQueue{}, a.SettlementConfirm, processwatch.NativeObservation{})
			if winner != nil {
				response = settlementview.Task(winner.Challenge, winner)
			}
			return response, confirmErr
		}
		if !task.RecordAbsent(readErr) {
			return response, readErr
		}
	}
	queue, queueErr := queueproof.Observe(ctx, store, td, options, runtime.Lookup)
	if queueErr != nil {
		return nil, queueErr
	}
	if a.SettlementPrepare {
		_, challenge, prepareErr := td.PrepareOperatorDispositionContext(ctx, queue, processwatch.NativeObservation{})
		if prepareErr == nil {
			response = settlementview.Task(challenge, nil)
		}
		return response, prepareErr
	}
	winner, confirmErr := td.ConfirmOperatorDispositionContext(ctx, queue, a.SettlementConfirm, processwatch.NativeObservation{})
	if winner != nil {
		response = settlementview.Task(winner.Challenge, winner)
	}
	return response, confirmErr
}
