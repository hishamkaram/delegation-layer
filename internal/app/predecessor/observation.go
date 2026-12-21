package predecessor

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	supervisorcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/cleanup"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type (
	Stage string
	State string
	Cause string
)

const (
	PreconditionStage Stage = "precondition"
	ProbeStage        Stage = "predecessor_probe"
	QueueStage        Stage = "queue_snapshot"
	AssessmentStage   Stage = "maintenance_assessment"
	CompletedStage    Stage = "completed"
	Observed          State = "observed"
	Blocked           State = "blocked"
	Failed            State = "failed"
	NoFailure         Cause = ""
	Deadline          Cause = "deadline_exceeded"
	Cancelled         Cause = "cancelled"
	Unavailable       Cause = "predecessor_unavailable"
	OperationalFault  Cause = "operational_fault"
	BindingFailed     Cause = "binding_verification_failed"
	SubjectChanged    Cause = "subject_changed"
)

// This is dated prefix evidence, never migration, readiness or Wait authority.
type Observation struct {
	TransportSource       pueue.PrivateUpgradePredecessorTransportSource `json:"transport_source,omitempty"`
	ProbeReason           pueue.PrivateSavedProbeNotReadyReason          `json:"probe_reason,omitempty"`
	ObservedAt            string                                         `json:"observed_at"`
	Stage                 Stage                                          `json:"stage"`
	State                 State                                          `json:"state"`
	Cause                 Cause                                          `json:"cause,omitempty"`
	MaintenanceAssessment *Assessment                                    `json:"maintenance_assessment,omitempty"`
}

type Assessment struct {
	Readiness    string                                    `json:"readiness"`
	ActiveWork   string                                    `json:"active_work"`
	FirstBlocker *supervisormaintenance.MaintenanceBlocker `json:"first_blocker,omitempty"`
}

var (
	errPrecondition   = errors.New("upgrade predecessor observation precondition is not met")
	ErrUnavailable    = errors.New("exact upgrade predecessor is unavailable")
	ErrCleanup        = errors.New("upgrade predecessor observation cleanup failed")
	ErrSubjectChanged = errors.New("upgrade predecessor observation subject changed")
)

func (observation *Observation) ObserveLocked(ctx context.Context, store *taskdir.Store, pin taskdir.RootPin, operation upgradestate.UpgradeOperationID, options pueue.Options, cleanup func() *supervisorcleanup.Cleanup) (mode, phase string, resultErr error) {
	expected, found, readErr := upgradeview.Observe(ctx, pin, operation)
	if readErr != nil {
		return mode, phase, readErr
	}
	if !found || expected.Completed {
		return mode, phase, errPrecondition
	}
	subject, readErr := pueue.ReadPrivateUpgradePredecessorSubjectWithLock(ctx, pin, expected)
	if readErr != nil {
		return mode, phase, readErr
	}
	mode = string(expected.Mode)
	phase = string(expected.Phase)
	if !eligible(subject) {
		return mode, phase, errPrecondition
	}
	workErr := observation.observeWork(ctx, store, pin, subject, options, cleanup)
	after, afterErr := pueue.ReadPrivateUpgradePredecessorSubjectWithLock(ctx, pin, expected)
	afterErr = continuityError(subject, after, afterErr)
	if afterErr != nil {
		observation.MaintenanceAssessment = nil
		observation.ProbeReason = ""
		observation.TransportSource = ""
	}
	return mode, phase, errors.Join(workErr, afterErr)
}

// A failed root read does not prove a different root. Mixed identity/read
// faults retain their operational cause instead of manufacturing subject drift.
func continuityError(before, after upgradediagnostic.PredecessorSubject, cause error) error {
	changed := cause == nil && !before.Equal(after) || after.Diagnostic.Fault == "operation_changed" ||
		prooferr.AllErrorCauses(cause, func(leaf error) bool { return prooferr.ExactCause(leaf, taskfault.ErrIdentityMismatch) })
	if changed {
		return errors.Join(ErrSubjectChanged, cause)
	}
	return cause
}

func eligible(subject upgradediagnostic.PredecessorSubject) bool {
	d := subject.Diagnostic
	shutdown := d.PredecessorShutdown
	return subject.Observation.Phase == upgradestate.UpgradeMigrating && !subject.Observation.Completed &&
		d.Migration == "target_prepared" && d.Target == "validated" && d.SelectedPair == "recorded_present" &&
		d.PredecessorStart == "none" && d.SuccessorStart == "none" && d.Fault == "" && shutdown != nil &&
		!shutdown.Requested && !shutdown.Dispatched && !shutdown.Acknowledged && !shutdown.Stopped
}

func (observation *Observation) observeWork(ctx context.Context, store *taskdir.Store, pin taskdir.RootPin, subject upgradediagnostic.PredecessorSubject, options pueue.Options, cleanup func() *supervisorcleanup.Cleanup) (resultErr error) {
	observation.Stage = ProbeStage
	options.RuntimeClientExecutable = subject.ClientExecutable
	client, transport, err := pueue.ObservePrivateUpgradePredecessorTransportWithLock(ctx, pin, subject, options)
	observation.TransportSource = transport.TransportSource
	if err != nil {
		return err
	}
	if client == nil {
		observation.ProbeReason = transport.NotReadyReason
		return ErrUnavailable
	}
	defer func() {
		if closeErr := client.CloseAfterPending(resultErr); closeErr != nil {
			resultErr = errors.Join(resultErr, ErrCleanup, closeErr)
		}
	}()
	if client.Binding() != subject.Observation.Predecessor {
		return ErrSubjectChanged
	}
	observation.Stage = QueueStage
	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		return err
	}
	observation.Stage = AssessmentStage
	assessment, err := cleanup().AssessMaintenance(ctx, store, subject.Observation.Predecessor, snapshot.Jobs)
	observation.MaintenanceAssessment = &Assessment{Readiness: assessment.Readiness, ActiveWork: assessment.ActiveWork, FirstBlocker: assessment.FirstBlocker}
	if err != nil {
		return err
	}
	return nil
}

func (observation *Observation) Finish(cause error, at time.Time) string {
	observation.ObservedAt = at.UTC().Format(time.RFC3339Nano)
	if cause == nil {
		observation.Stage = CompletedStage
	}
	observation.State, observation.Cause = Disposition(cause)
	pureUnavailable := prooferr.AllErrorCauses(cause, func(leaf error) bool { return prooferr.ExactCause(leaf, ErrUnavailable) })
	if !pureUnavailable {
		observation.ProbeReason = ""
	}
	bindingRoute := observation.Stage == ProbeStage && prooferr.AllErrorCauses(cause, func(leaf error) bool { return prooferr.ExactCause(leaf, queueprotocol.ErrBinding) })
	if cause != nil && !pureUnavailable && !bindingRoute {
		observation.TransportSource = ""
	}
	if errors.Is(cause, ErrCleanup) || errors.Is(cause, ErrSubjectChanged) || leaseFault(cause) {
		observation.MaintenanceAssessment = nil
		observation.TransportSource = ""
	}
	failureMessage := "upgrade predecessor observation did not complete; preserve the exact operation"
	if bindingRoute && (observation.TransportSource == pueue.PrivateUpgradePredecessorRecordedPrimary || observation.TransportSource == pueue.PrivateUpgradePredecessorValidatedAlias) {
		observation.State, observation.Cause = Failed, BindingFailed
		failureMessage = "predecessor binding verification failed; preserve the exact operation"
	}
	return failureMessage
}

func Disposition(cause error) (State, Cause) {
	if cause == nil {
		return Observed, NoFailure
	}
	if errors.Is(cause, ErrCleanup) || leaseFault(cause) {
		return Failed, OperationalFault
	}
	if supervisormaintenance.MaintenanceBusy(cause) || prooferr.AllErrorCauses(cause, func(leaf error) bool { return prooferr.ExactCause(leaf, errPrecondition) }) {
		return Blocked, NoFailure
	}
	if errors.Is(cause, ErrSubjectChanged) {
		return Failed, SubjectChanged
	}
	// An interrupted assessment may also have seen busy resources; neither
	// is a fault, so the interruption names the disposition.
	if reason, interrupted := supervisormaintenance.MaintenanceObservationInterrupted(cause); interrupted {
		if reason == supervisormaintenance.MaintenanceCanceledReason {
			return Failed, Cancelled
		}
		return Failed, Deadline
	}
	for _, candidate := range []struct {
		err    error
		state  State
		reason Cause
	}{
		{context.DeadlineExceeded, Failed, Deadline},
		{context.Canceled, Failed, Cancelled},
		{ErrUnavailable, Blocked, Unavailable},
	} {
		if prooferr.AllErrorCauses(cause, func(leaf error) bool { return prooferr.ExactCause(leaf, candidate.err) }) {
			return candidate.state, candidate.reason
		}
	}
	return Failed, OperationalFault
}

func leaseFault(cause error) bool {
	var cleanup *pueue.BootstrapCleanupError
	return errors.As(cause, &cleanup) || taskdir.CleanupFault(cause)
}
