package taskstatus

import (
	"context"
	"errors"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/interactionview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/offerread"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/operatorview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/removal"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/queuereconcile"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stopupdate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/supervisorwait"
)

func Status(store *taskdir.Store, td *taskdir.TaskDir, options superroute.SupervisorOptions, runner string, catalog commonprovider.Catalog) (result StatusResult, resultErr error) {
	return StatusContext(context.Background(), store, td, options, runner, catalog)
}

func StatusContext(ctx context.Context, store *taskdir.Store, td *taskdir.TaskDir, options superroute.SupervisorOptions, runner string, catalog commonprovider.Catalog) (result StatusResult, resultErr error) {
	options.AdmissionStore = store
	handled, removalErr := observeStoredStatus(ctx, store, td, options, catalog, &result)
	if handled {
		return result, removalErr
	}

	req, meta, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		return result, errors.Join(err, removalErr)
	}
	submission, err := td.ReadSubmission()
	if task.RecordAbsent(err) {
		result.Admission, result.AdmissionObserved = task.AdmissionNotAdmitted, true
		// An unsubmitted task can carry a permanent automatic refusal. Expose
		// its truthful cause without inventing execution or terminal outcome.
		result.Stops, err = offerread.ReadTimeoutRecords(td)
		result.StopsRead = err == nil
		return result, errors.Join(err, removalErr)
	}
	if err != nil {
		return result, errors.Join(err, removalErr)
	}
	// A failed local cancellation read cannot stand in for a queue
	// observation. Preserve both causes and never issue a continuation.
	result.ControlObservation = true
	prepared, err := options.ObserveSubmittedSupervisor(ctx, store, submission, meta, runner)
	if err != nil && !supervisorwait.UncertainOnly(err) {
		// A successful preparation may return its client beside a later owned
		// RootSH release fault. Dispose the client before returning that owner error.
		return result, supervisorprivateadmission.ClosePrivateAdmissionTransition(prepared.Client, errors.Join(err, removalErr))
	}
	var observation queueobservation.Observation
	var reconcileErr error
	switch client := prepared.Client; {
	case err != nil:
		// Pure preparation uncertainty completed no queue observation, so it
		// reports only its unfinished command. The local durable records still
		// own any interruption or timeout offer derived below.
		reconcileErr = err
		result.Pending = projected.UncertaintyPending(err)
	case client != nil:
		defer func() { supervisorclient.CloseMaintenance(client, resultErr) }()
		observation, reconcileErr = queuereconcile.Attempt(ctx, store.Root, td, req, meta, spec, metaHash, prepared, &result.Observation)
	default:
		observation, reconcileErr = queuereconcile.ReconcileStatus(ctx, store.Root, td, req, meta, spec, metaHash, options, &result.Observation)
	}
	if removalErr != nil || errors.Is(reconcileErr, prooferr.ErrUncertainDurability) {
		// A failed proof or unreadable stop prevents further stop updates.
		return result, errors.Join(reconcileErr, removalErr)
	}
	reconcileErr = errors.Join(reconcileErr, stopupdate.UpdateStatusStops(ctx, td, &result.Observation, observation))
	if reconcileErr != nil && !supervisorwait.UncertainOnly(reconcileErr) {
		// A concrete fault is the authoritative result; the optional
		// continuation offer must not advertise guidance beside it.
		return result, reconcileErr
	}
	if records, recordsErr := offerread.ReadTimeoutRecords(td); recordsErr == nil {
		offer, offerErr := offerread.ObserveTimeoutContinuationWithRecordsContext(ctx, store.Root, td, req, meta, records, catalog)
		if offer != nil {
			result.Continuation = offer
		}
		reconcileErr = errors.Join(reconcileErr, offerErr)
	} else {
		reconcileErr = errors.Join(reconcileErr, recordsErr)
	}
	return result, reconcileErr
}

func observeTerminalStatus(ctx context.Context, root string, td *taskdir.TaskDir, options superroute.SupervisorOptions, catalog commonprovider.Catalog, observed *projected.Observation) error {
	req, meta, _, _, err := td.PreparedIdentity()
	if err != nil {
		return err
	}
	if records, recordsErr := offerread.ReadTimeoutRecords(td); recordsErr == nil {
		// The outcome stays authoritative when optional timeout metadata
		// is malformed or stale.
		offer, offerErr := offerread.ObserveTimeoutContinuationWithRecordsContext(ctx, root, td, req, meta, records, catalog)
		if offerErr == nil {
			observed.Continuation = offer
		}
	}
	return nil
}

func observeStoredStatus(ctx context.Context, store *taskdir.Store, td *taskdir.TaskDir, options superroute.SupervisorOptions, catalog commonprovider.Catalog, result *StatusResult) (bool, error) {
	inspection, err := td.ReportContext(ctx)
	interaction, provider, interactionErr := interactionview.ReadInteraction(td)
	result.Interaction, result.InteractionProvider, result.Inspection = interaction, provider, inspection
	if !inspection.Terminal() {
		err = errors.Join(err, interactionErr)
	}
	if err != nil {
		return true, err
	}
	if inspection.Terminal() {
		err = observeTerminalStatus(ctx, store.Root, td, options, catalog, &result.Observation)
		return true, err
	}
	result.OperatorDisposition, err = operatorview.ObserveAdministrativeSettlement(ctx, td, inspection)
	if err != nil || result.OperatorDisposition != nil {
		if result.OperatorDisposition != nil {
			result.Admission, result.AdmissionObserved = task.AdmissionAdmitted, true
			result.Liveness, result.LivenessObserved = task.LivenessUndetermined, true
		}
		return true, err
	}
	// Only proven removal completes observation here. Carry a local
	// fault through the normal supervisor check on submitted tasks.
	return removal.Observe(ctx, td, inspection, &result.Observation)
}
