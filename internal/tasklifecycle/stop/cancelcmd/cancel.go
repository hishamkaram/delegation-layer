package cancelcmd

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stop"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stop/cancelcmd/internal/cancelresult"
)

type CancellationFailure uint8

const (
	CancellationFailureGeneral CancellationFailure = iota
	CancellationFailureSubmissionRead
)

// Cancellation contains detached observations returned to the caller. These
// values cannot authorize work; taskdir's journals retain that authority.
type Cancellation struct {
	Inspection *taskfacts.TaskInspection
	Stop       *stop.Outcome
	Stops      []taskfacts.StopRecord
	StopsRead  bool
	Failure    CancellationFailure
}

// CancelWithRequestIDContext preserves the originating request across transport
// loss and retains the caller operation bound without changing task budget.
func CancelWithRequestIDContext(ctx context.Context, root string, td *taskdir.TaskDir, requestID string, options pueue.Options, lookup installation.ExecutableLookup, openControl stop.ControlClientOpener) (result Cancellation, resultErr error) {
	if err := ctx.Err(); err != nil {
		return result, err
	}
	// A terminal task ends the cancellation without a stored stop, so the
	// terminal record it rests on is proven first.
	inspection, err := td.InspectDurableContext(ctx)
	if err != nil {
		return result, err
	}
	result.Inspection = inspection
	if inspection.Terminal() {
		return result, nil
	}
	// A submission may have linked after the inspection. Prove a refusal
	// based on a guard first read by either of the following checks.
	_, meta, err := td.PreparedRecords()
	if err != nil {
		return result, td.ProvePreparedRefusal(err)
	}
	submission, err := td.ReadSubmission()
	if err == nil {
		if !supervisorref.SameSupervisorIdentity(submission.Supervisor, meta.SupervisorConfig) {
			return result, taskfault.ErrIdentityMismatch
		}
	} else if !task.RecordAbsent(err) {
		result.Failure = CancellationFailureSubmissionRead
		return result, td.ProvePreparedRefusal(err)
	}
	// Persist the stop request first. The active lifetime owner handles native
	// termination; only an idle task lets this command stop the saved queue row.
	requestID, err = cancellationRequestID(requestID)
	if err != nil {
		return result, err
	}

	outcome, stopErr := stop.Task(ctx, root, td, requestID, "user", options, lookup, openControl)
	route, stopErr := cancelresult.Decide(stopErr)
	switch route {
	case cancelresult.NoSnapshot:
		return result, stopErr
	case cancelresult.TerminalRace:
		return terminalAfterCancelRace(ctx, result, td, stopErr)
	case cancelresult.WithOutcome:
		result.Stop = &outcome
	case cancelresult.StoredOnly:
		// The existing stop owns the response.
	}
	return reportCancellationStop(ctx, result, td, stopErr)
}

// reportCancellationStop adds the stored stops and the task's final snapshot.
// A winner published meanwhile is reported only once proven.
func reportCancellationStop(ctx context.Context, result Cancellation, td *taskdir.TaskDir, stopErr error) (Cancellation, error) {
	records, recordsErr := td.ReadStopRecords()
	if recordsErr == nil {
		result.Stops, result.StopsRead = records, true
	}
	finalInspection, inspectErr := td.InspectPublicationContext(ctx)
	if inspectErr == nil {
		result.Inspection = finalInspection
	}
	return result, prooferr.JoinOutcome(stopErr, recordsErr, inspectErr)
}

func terminalAfterCancelRace(ctx context.Context, result Cancellation, td *taskdir.TaskDir, stopErr error) (Cancellation, error) {
	inspection, err := td.InspectDurableContext(ctx)
	if err == nil {
		result.Inspection = inspection
		if !inspection.Terminal() {
			return result, stopErr
		}
	}
	// The new inspection resolves the terminal race alone. A failed release
	// still owns its lease, even if the new proof also failed.
	if cancelresult.TerminalOnly(stopErr) {
		return result, err
	}
	return result, prooferr.JoinOutcome(stopErr, err)
}

func cancellationRequestID(requestID string) (string, error) {
	if requestID == "" {
		return randomid.NewRandomID()
	}
	return requestID, recordid.ValidateTaskID(requestID)
}
