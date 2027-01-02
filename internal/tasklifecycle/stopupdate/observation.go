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
		return unreadStops(ctx, td, response, queueEnded, err)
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
	response.Liveness = task.LivenessEnded
	refreshed, err := td.ReadStopRecords()
	if err != nil {
		return err
	}
	response.Stops, response.StopsRead = refreshed, true
	return nil
}

// unreadStops reports stop records that could not be read. They decide why a
// task stopped, not whether it ended, so a proven end of an ended row is still
// reported as one beside the fault.
func unreadStops(ctx context.Context, td *taskdir.TaskDir, response *projected.Observation, queueEnded bool, stopErr error) error {
	if !queueEnded || errors.Is(stopErr, prooferr.ErrUncertainDurability) {
		return stopErr
	}
	ready, err := td.StopTerminationReadyContext(ctx)
	if ready && err == nil {
		response.Liveness = task.LivenessEnded
	}
	return errors.Join(stopErr, err)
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
