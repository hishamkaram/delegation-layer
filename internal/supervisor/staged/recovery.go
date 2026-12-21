package staged

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/stagerace"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Receipt replay remains historical evidence. Check current execution
// permission separately, after its transaction returns and directly before
// the canonical queue callback enqueues. The caller already owns outer RootSH.
func RecoverStagedAuxiliaryObservationChecked(ctx context.Context, supervisor *pueue.Client, root string, observation queueobservation.InspectionObservation, receiptCommit pueue.InspectionObservationCommit, receiptMatches func(int64) error, commit pueue.InspectionObservationCommit, check func(context.Context) error) (queueobservation.InspectionObservation, error) {
	if ctx == nil {
		return observation, context.Canceled
	}
	if check == nil || receiptCommit == nil {
		return observation, fmt.Errorf("%w: auxiliary recovery requires current launch permission", task.ErrInvalidPermit)
	}
	if err := check(ctx); err != nil {
		return observation, err
	}
	checkedCommit := func(current queueobservation.InspectionObservation) error {
		if err := receiptCommit(current); err != nil {
			return err
		}
		if err := check(ctx); err != nil {
			return auxiliaryLaunchPermissionError{cause: err}
		}
		return nil
	}
	return recoverStagedAuxiliaryObservation(ctx, supervisor, root, observation, checkedCommit, receiptMatches, commit)
}

type auxiliaryLaunchPermissionError struct{ cause error }

func (auxiliaryLaunchPermissionError) Error() string   { return "auxiliary launch permission refused" }
func (e auxiliaryLaunchPermissionError) Unwrap() error { return e.cause }

// recoverStagedAuxiliaryObservation owns the scheduling receipt/enqueue race
// for both inspections and workspace helpers. Each journal supplies exact
// receipt publication and verification; this function never grants a new add.
func recoverStagedAuxiliaryObservation(ctx context.Context, supervisor *pueue.Client, root string, observation queueobservation.InspectionObservation, receiptCommit pueue.InspectionObservationCommit, receiptMatches func(int64) error, commit pueue.InspectionObservationCommit) (queueobservation.InspectionObservation, error) {
	recovered, recoverErr := supervisor.RecoverInspectionStagedWithGate(ctx, observation.Identity, observation.Job.ID, submission.SubmissionGate(root), receiptCommit)
	var permissionErr auxiliaryLaunchPermissionError
	if errors.As(recoverErr, &permissionErr) {
		return recovered, recoverErr
	}
	if !stagerace.CanReobserve(recovered.Job.State, recovered.Pending != nil, recoverErr) {
		return recovered, recoverErr
	}
	if receiptErr := receiptMatches(observation.Job.ID); receiptErr != nil {
		return recovered, errors.Join(recoverErr, receiptErr)
	}
	// Another observer may have enqueued the exact receipted row between
	// the first Stashed observation and recovery. Reobserve under the
	// supervisor lease and run the original acceptance callback there so a
	// Running or Ended race cannot lose its application-side evidence.
	current, currentErr := supervisor.ReconcileInspectionWithLease(ctx, observation.Identity, commit)
	// CanReobserve proved the earlier error was only a stale queue marker.
	// Preserve the fresh failure intact. Adding a second unknown would make
	// a single transient status look like two failed observations to polling.
	if errors.Is(currentErr, queueprotocol.ErrUnknown) {
		return current, currentErr
	}
	if currentErr != nil || !current.Matched || current.Job.ID != observation.Job.ID {
		return current, errors.Join(recoverErr, currentErr)
	}
	switch current.Job.State {
	case queueprotocol.StateQueued, queueprotocol.StateRunning, queueprotocol.StateEnded:
		return current, nil
	case queueprotocol.StateUnknown, queueprotocol.StateStashed:
		return current, recoverErr
	}
	return current, recoverErr
}

func PendingInspectionCommand(err error) *pueue.Pending {
	var inFlight *pueue.InFlightError
	if !errors.As(err, &inFlight) || inFlight == nil {
		return nil
	}
	return inFlight.Pending
}
