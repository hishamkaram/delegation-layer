package stopupdate

import (
	"context"
	"errors"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stopupdate/internal/stopdebt"
)

func UpdateStatusStops(ctx context.Context, td *taskdir.TaskDir, response *projected.Observation, observation queueobservation.Observation) error {
	if ctx == nil {
		return context.Canceled
	}
	response.LivenessObserved = true
	queueEnded := observation.State == queueprotocol.StateEnded && observation.Matched
	if queueEnded {
		response.Liveness = task.LivenessRunning
	} else {
		response.Liveness = queueview.LivenessFromQueue(observation.State)
	}
	records, err := td.ReadStopRecords()
	if err != nil {
		return err
	}
	if !queueEnded {
		response.Stops, response.StopsRead = records, true
		return nil
	}
	facts := stopfacts.StopObservationFacts{NumericTaskID: observation.NumericTaskID, State: "ended", Terminated: true}
	owed := stopdebt.Owed(records, facts)
	if err = recoverEndedLifetime(ctx, td, len(owed) != 0); errors.Is(err, guardianrecovery.ErrRecoveryPending) {
		response.Liveness = task.LivenessRunning
		response.Pending = projected.PendingLifetimeFinalization
		response.Stops, response.StopsRead = records, true
		return nil
	} else if err != nil {
		return err
	}
	ready, err := td.StopTerminationReadyContext(ctx)
	if err != nil {
		return err
	}
	if !ready {
		response.Stops, response.StopsRead = records, true
		return nil
	}
	// An observation whose proof failed stops the pass: its visible record
	// must not be refreshed into the response, nor the row reported ended.
	var recordErr error
	for _, requestID := range owed {
		err = td.RecordStopObservationContext(ctx, requestID, facts)
		if errors.Is(err, prooferr.ErrUncertainDurability) {
			return errors.Join(recordErr, err)
		}
		recordErr = errors.Join(recordErr, err)
	}
	if recordErr != nil {
		return recordErr
	}
	refreshed, err := td.ReadStopRecords()
	if err != nil {
		return err
	}
	response.Liveness = task.LivenessEnded
	response.Stops, response.StopsRead = refreshed, true
	return nil
}

// recoverEndedLifetime finishes the lifetime of an ended row. With nothing to
// record, a lifetime that already reads closed needs no recovery, so status
// reports it without taking the owner lease or proving its records again. A
// status that owes an observation writes under that lease, so it goes through
// recovery, which reports a still-finishing owner as pending instead of
// waiting for it.
func recoverEndedLifetime(ctx context.Context, td *taskdir.TaskDir, writes bool) error {
	if !writes {
		if _, err := guardianclosure.ReadClosureProof(ctx, td); err == nil {
			return nil
		}
	}
	return guardianrecovery.RecoverTaskLifetime(ctx, td)
}
