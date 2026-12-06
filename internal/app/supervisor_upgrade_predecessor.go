package app

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
)

type (
	SupervisorUpgradePredecessorStage string
	SupervisorUpgradePredecessorState string
	SupervisorUpgradePredecessorCause string
)

const (
	upgradePredecessorPreconditionStage SupervisorUpgradePredecessorStage = "precondition"
	upgradePredecessorProbeStage        SupervisorUpgradePredecessorStage = "predecessor_probe"
	upgradePredecessorQueueStage        SupervisorUpgradePredecessorStage = "queue_snapshot"
	upgradePredecessorAssessmentStage   SupervisorUpgradePredecessorStage = "maintenance_assessment"
	upgradePredecessorCompletedStage    SupervisorUpgradePredecessorStage = "completed"
	upgradePredecessorObserved          SupervisorUpgradePredecessorState = "observed"
	upgradePredecessorBlocked           SupervisorUpgradePredecessorState = "blocked"
	upgradePredecessorFailed            SupervisorUpgradePredecessorState = "failed"
	upgradePredecessorNoFailure         SupervisorUpgradePredecessorCause = ""
	upgradePredecessorDeadline          SupervisorUpgradePredecessorCause = "deadline_exceeded"
	upgradePredecessorCancelled         SupervisorUpgradePredecessorCause = "cancelled"
	upgradePredecessorUnavailable       SupervisorUpgradePredecessorCause = "predecessor_unavailable"
	upgradePredecessorOperationalFault  SupervisorUpgradePredecessorCause = "operational_fault"
	upgradePredecessorBindingFailed     SupervisorUpgradePredecessorCause = "binding_verification_failed"
	upgradePredecessorSubjectChanged    SupervisorUpgradePredecessorCause = "subject_changed"
)

// This is dated prefix evidence, never migration, readiness or Wait authority.
type SupervisorUpgradePredecessorObservation struct {
	TransportSource       pueue.PrivateUpgradePredecessorTransportSource `json:"transport_source,omitempty"`
	ProbeReason           pueue.PrivateSavedProbeNotReadyReason          `json:"probe_reason,omitempty"`
	ObservedAt            string                                         `json:"observed_at"`
	Stage                 SupervisorUpgradePredecessorStage              `json:"stage"`
	State                 SupervisorUpgradePredecessorState              `json:"state"`
	Cause                 SupervisorUpgradePredecessorCause              `json:"cause,omitempty"`
	MaintenanceAssessment *SupervisorUpgradePredecessorAssessment        `json:"maintenance_assessment,omitempty"`
}

type SupervisorUpgradePredecessorAssessment struct {
	Readiness    string                         `json:"readiness"`
	ActiveWork   string                         `json:"active_work"`
	FirstBlocker *supervisor.MaintenanceBlocker `json:"first_blocker,omitempty"`
}

var (
	errUpgradePredecessorPrecondition   = errors.New("upgrade predecessor observation precondition is not met")
	errUpgradePredecessorUnavailable    = errors.New("exact upgrade predecessor is unavailable")
	errUpgradePredecessorCleanup        = errors.New("upgrade predecessor observation cleanup failed")
	errUpgradePredecessorSubjectChanged = errors.New("upgrade predecessor observation subject changed")
)

func supervisorUpgradePredecessor(parent context.Context, a Arguments, deps Dependencies) (result commandResult) {
	response := newSupervisorCommandResponse("status")
	observation := &SupervisorUpgradePredecessorObservation{Stage: upgradePredecessorPreconditionStage}
	response.SupervisorControl.Upgrade = &SupervisorUpgradeResponse{OperationID: a.SupervisorUpgradePredecessor, PredecessorObservation: observation}
	var cause error
	defer func() { result = finishUpgradePredecessorObservation(response, observation, cause) }()
	operation, err := pueue.ParseUpgradeOperationID(a.SupervisorUpgradePredecessor)
	if err != nil {
		cause = err
		return
	}
	root, err := tasklifecycle.ResolveRoot(a.Root)
	if err != nil {
		cause = err
		return
	}
	if parent == nil {
		cause = context.Canceled
		return
	}
	options := supervisorControlOptions(deps)
	options.WaitForPendingClose = true
	ctx, cancel := supervisor.ControlContextWithParent(parent, options)
	defer cancel()
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, root, deps.storeDependencies().registry())
	if err != nil {
		cause = err
		return
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			cause = errors.Join(cause, errUpgradePredecessorCleanup, closeErr)
		}
	}()
	response.RootID = store.RootID
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		cause = err
		return
	}
	cause = pueue.WithExistingBootstrapLockContext(ctx, store.Root, func(locked context.Context) error {
		return observeUpgradePredecessorLocked(locked, store, pin, operation, options, response.SupervisorControl)
	})
	return
}

func observeUpgradePredecessorLocked(ctx context.Context, store *taskdir.Store, pin taskdir.RootPin, operation pueue.UpgradeOperationID, options pueue.Options, control *SupervisorControlResponse) error {
	observation := control.Upgrade.PredecessorObservation
	expected, found, readErr := pueue.ObservePrivateUpgrade(ctx, pin, operation)
	if readErr != nil {
		return readErr
	}
	if !found || expected.Completed {
		return errUpgradePredecessorPrecondition
	}
	subject, readErr := pueue.ReadPrivateUpgradePredecessorSubjectWithLock(ctx, pin, expected)
	if readErr != nil {
		return readErr
	}
	control.Upgrade.Mode = string(expected.Mode)
	control.Upgrade.Phase = string(expected.Phase)
	if !upgradePredecessorEligible(subject) {
		return errUpgradePredecessorPrecondition
	}
	workErr := observeUpgradePredecessorWork(ctx, store, pin, subject, options, observation)
	after, afterErr := pueue.ReadPrivateUpgradePredecessorSubjectWithLock(ctx, pin, expected)
	afterErr = upgradePredecessorContinuityError(subject, after, afterErr)
	if afterErr != nil {
		observation.MaintenanceAssessment = nil
		observation.ProbeReason = ""
		observation.TransportSource = ""
	}
	return errors.Join(workErr, afterErr)
}

// A failed root read does not prove a different root. Mixed identity/read
// faults retain their operational cause instead of manufacturing subject drift.
func upgradePredecessorContinuityError(before, after pueue.PrivateUpgradePredecessorSubject, cause error) error {
	changed := cause == nil && !before.Equal(after) || after.Diagnostic.Fault == "operation_changed" ||
		task.AllErrorCauses(cause, func(leaf error) bool { return exactRuntimeRestartCause(leaf, task.ErrIdentityMismatch) })
	if changed {
		return errors.Join(errUpgradePredecessorSubjectChanged, cause)
	}
	return cause
}

func upgradePredecessorEligible(subject pueue.PrivateUpgradePredecessorSubject) bool {
	d := subject.Diagnostic
	shutdown := d.PredecessorShutdown
	return subject.Observation.Phase == pueue.UpgradeMigrating && !subject.Observation.Completed &&
		d.Migration == "target_prepared" && d.Target == "validated" && d.SelectedPair == "recorded_present" &&
		d.PredecessorStart == "none" && d.SuccessorStart == "none" && d.Fault == "" && shutdown != nil &&
		!shutdown.Requested && !shutdown.Dispatched && !shutdown.Acknowledged && !shutdown.Stopped
}

func observeUpgradePredecessorWork(ctx context.Context, store *taskdir.Store, pin taskdir.RootPin, subject pueue.PrivateUpgradePredecessorSubject, options pueue.Options, observation *SupervisorUpgradePredecessorObservation) (resultErr error) {
	observation.Stage = upgradePredecessorProbeStage
	options.RuntimeClientExecutable = subject.ClientExecutable
	client, transport, err := pueue.ObservePrivateUpgradePredecessorTransportWithLock(ctx, pin, subject, options)
	observation.TransportSource = transport.TransportSource
	if err != nil {
		return err
	}
	if client == nil {
		observation.ProbeReason = transport.NotReadyReason
		return errUpgradePredecessorUnavailable
	}
	defer func() {
		if closeErr := client.CloseAfterPending(resultErr); closeErr != nil {
			resultErr = errors.Join(resultErr, errUpgradePredecessorCleanup, closeErr)
		}
	}()
	if client.Binding() != subject.Observation.Predecessor {
		return errUpgradePredecessorSubjectChanged
	}
	observation.Stage = upgradePredecessorQueueStage
	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		return err
	}
	observation.Stage = upgradePredecessorAssessmentStage
	assessment, err := privateCleanupOwner().AssessMaintenance(ctx, store, subject.Observation.Predecessor, snapshot.Jobs)
	observation.MaintenanceAssessment = &SupervisorUpgradePredecessorAssessment{Readiness: assessment.Readiness, ActiveWork: assessment.ActiveWork, FirstBlocker: assessment.FirstBlocker}
	if err != nil {
		return err
	}
	return nil
}

func finishUpgradePredecessorObservation(response Response, observation *SupervisorUpgradePredecessorObservation, cause error) commandResult {
	observation.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if cause == nil {
		observation.Stage = upgradePredecessorCompletedStage
	}
	observation.State, observation.Cause = upgradePredecessorDisposition(cause)
	pureUnavailable := task.AllErrorCauses(cause, func(leaf error) bool { return exactRuntimeRestartCause(leaf, errUpgradePredecessorUnavailable) })
	if !pureUnavailable {
		observation.ProbeReason = ""
	}
	bindingRoute := observation.Stage == upgradePredecessorProbeStage && task.AllErrorCauses(cause, func(leaf error) bool { return exactRuntimeRestartCause(leaf, pueue.ErrBinding) })
	if cause != nil && !pureUnavailable && !bindingRoute {
		observation.TransportSource = ""
	}
	if errors.Is(cause, errUpgradePredecessorCleanup) || errors.Is(cause, errUpgradePredecessorSubjectChanged) || upgradePredecessorLeaseFault(cause) {
		observation.MaintenanceAssessment = nil
		observation.TransportSource = ""
	}
	failureMessage := "upgrade predecessor observation did not complete; preserve the exact operation"
	if bindingRoute && (observation.TransportSource == pueue.PrivateUpgradePredecessorRecordedPrimary || observation.TransportSource == pueue.PrivateUpgradePredecessorValidatedAlias) {
		observation.State, observation.Cause = upgradePredecessorFailed, upgradePredecessorBindingFailed
		failureMessage = "predecessor binding verification failed; preserve the exact operation"
	}
	control := response.SupervisorControl
	control.State, control.ActiveWork, control.MigrationReadiness, control.NextAction = "blocked", "unknown", "unknown", "stop_and_report"
	if cause != nil {
		return failedSupervisorCause(response, failureMessage, cause, 1)
	}
	return commandResult{response: response}
}

func upgradePredecessorDisposition(cause error) (SupervisorUpgradePredecessorState, SupervisorUpgradePredecessorCause) {
	if cause == nil {
		return upgradePredecessorObserved, upgradePredecessorNoFailure
	}
	if errors.Is(cause, errUpgradePredecessorCleanup) || upgradePredecessorLeaseFault(cause) {
		return upgradePredecessorFailed, upgradePredecessorOperationalFault
	}
	if supervisor.MaintenanceBusy(cause) || task.AllErrorCauses(cause, func(leaf error) bool { return exactRuntimeRestartCause(leaf, errUpgradePredecessorPrecondition) }) {
		return upgradePredecessorBlocked, upgradePredecessorNoFailure
	}
	if errors.Is(cause, errUpgradePredecessorSubjectChanged) {
		return upgradePredecessorFailed, upgradePredecessorSubjectChanged
	}
	// An interrupted assessment may also have seen busy resources; neither
	// is a fault, so the interruption names the disposition.
	if reason, interrupted := supervisor.MaintenanceObservationInterrupted(cause); interrupted {
		if reason == supervisor.MaintenanceCanceledReason {
			return upgradePredecessorFailed, upgradePredecessorCancelled
		}
		return upgradePredecessorFailed, upgradePredecessorDeadline
	}
	for _, candidate := range []struct {
		err    error
		state  SupervisorUpgradePredecessorState
		reason SupervisorUpgradePredecessorCause
	}{
		{context.DeadlineExceeded, upgradePredecessorFailed, upgradePredecessorDeadline},
		{context.Canceled, upgradePredecessorFailed, upgradePredecessorCancelled},
		{errUpgradePredecessorUnavailable, upgradePredecessorBlocked, upgradePredecessorUnavailable},
	} {
		if task.AllErrorCauses(cause, func(leaf error) bool { return exactRuntimeRestartCause(leaf, candidate.err) }) {
			return candidate.state, candidate.reason
		}
	}
	return upgradePredecessorFailed, upgradePredecessorOperationalFault
}

func upgradePredecessorLeaseFault(cause error) bool {
	var cleanup *pueue.BootstrapCleanupError
	return errors.As(cause, &cleanup) || taskdir.CleanupFault(cause)
}
