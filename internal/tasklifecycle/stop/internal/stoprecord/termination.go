package stoprecord

import (
	"context"
	"errors"

	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func RecordTermination(ctx context.Context, td *taskdir.TaskDir, requestID string, result pueue.StopResult) (bool, error) {
	if ctx == nil {
		return false, context.Canceled
	}
	if td == nil {
		return false, task.ErrEvidenceFault
	}
	if !result.Matched || result.ObservedState != queueprotocol.StateEnded || result.NumericTaskID == nil {
		return false, nil
	}
	if err := guardianrecovery.RecoverTaskLifetime(ctx, td); errors.Is(err, guardianrecovery.ErrRecoveryPending) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	ready, err := td.StopTerminationReadyContext(ctx)
	if err != nil || !ready {
		return false, err
	}
	err = td.RecordStopObservationContext(ctx, requestID, stopfacts.StopObservationFacts{NumericTaskID: *result.NumericTaskID, State: "ended", Terminated: true})
	return err == nil, err
}
