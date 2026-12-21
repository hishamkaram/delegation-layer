package quiescence

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	inspectionmaintenance "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/internal/inventory"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/internal/queuerows"
	quiescencelease "github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/lease"
	dispositionpermission "github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/permission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

// CheckRuntimeQuiescence establishes root-wide canonical closure before its
// caller replaces the root context on that answer, so every closure it accepts
// is proven durable. The application owns bootstrap EX and the selected
// binding; this check grants no shutdown, recovery or task mutation authority
// and writes nothing.
func CheckRuntimeQuiescence(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
	return checkRuntimeQuiescence(ctx, store, binding, jobs, false, scanread.Prove)
}

// CheckMaintenanceQuiescence derives its preparation-only rule from the
// canonical exact-root Drain under the actual generation SH or caller's EX.
// No caller-provided readiness flag can enable the narrower inspection. Its
// caller is a mutating migration owner, so proven closures are recorded.
func CheckMaintenanceQuiescence(parent context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
	if parent == nil || store == nil {
		return task.ErrInvalidPermit
	}
	ctx, cancel := maintenancepolicy.ObservationContext(parent)
	defer cancel()
	return maintenancepolicy.MarkInterruption(ctx, quiescencelease.WithMaintenanceLease(ctx, store, func(locked context.Context) error {
		return CheckWithLease(locked, store, binding, jobs, scanread.Record)
	}))
}

func CheckWithLease(locked context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, jobs []queuestatus.Job, recording scanread.Mode) error {
	pin, err := store.PinRootContext(locked)
	if err != nil {
		return err
	}
	observed, found, err := upgradeview.Observe(locked, pin, "")
	if err != nil {
		return err
	}
	if found && (observed.Completed || observed.Predecessor != binding) {
		return taskfault.ErrIdentityMismatch
	}
	return checkRuntimeQuiescence(locked, store, binding, jobs, found, recording)
}

// CheckRuntimeRestartQuiescence retains the explicit restart subject. The
// canonical reader, not the callback, validates the exact pending fence before
// preparation-only records can be considered for maintenance. Its caller is
// the restart authorization owner, so proven closures are recorded.
func CheckRuntimeRestartQuiescence(parent context.Context, store *taskdir.Store, from restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
	if parent == nil || store == nil {
		return task.ErrInvalidPermit
	}
	ctx, cancel := maintenancepolicy.ObservationContext(parent)
	defer cancel()
	return maintenancepolicy.MarkInterruption(ctx, checkRuntimeRestartQuiescence(ctx, store, from, binding, jobs))
}

func checkRuntimeRestartQuiescence(ctx context.Context, store *taskdir.Store, from restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
	if err := pueue.RequireRuntimeRestartBootstrap(ctx, store.Root); err != nil {
		return err
	}
	pending, err := restartview.Pending(ctx, store.Root)
	if err != nil || !pending {
		if err != nil {
			return err
		}
		return checkRuntimeQuiescence(ctx, store, binding, jobs, false, scanread.Record)
	}
	observed, err := restartview.Observe(ctx, store.Root, from)
	if err != nil {
		return err
	}
	if observed.From != from || observed.Binding != binding || observed.Phase == restartstate.RuntimeRestartReady {
		return taskfault.ErrIdentityMismatch
	}
	return checkRuntimeQuiescence(ctx, store, binding, jobs, true, scanread.Record)
}

func checkRuntimeQuiescence(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, jobs []queuestatus.Job, fenced bool, recording scanread.Mode) error {
	if ctx == nil || store == nil {
		return task.ErrInvalidPermit
	}
	if err := supervisorref.ValidateFreshSupervisorRef(binding); err != nil {
		return err
	}
	if !supervisorroot.IsPrivateConfig(store.Root, binding.ConfigPath) {
		return taskfault.ErrIdentityMismatch
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	candidates, err := inventory.Read(ctx, store, true)
	if err != nil {
		return RuntimeQuiescenceError(err)
	}
	if err = queuerows.Validate(store.RootID, jobs, candidates); err != nil {
		return err
	}
	if err = inspectRuntimeCandidates(ctx, store, candidates, fenced, binding, jobs, recording); err != nil {
		return err
	}
	after, err := store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !after.Equal(pin) {
		return taskfault.ErrIdentityMismatch
	}
	return ctx.Err()
}

// inspectRuntimeCandidates stops at the caller's deadline or cancellation:
// every later candidate would fail the same way and prove nothing about its
// own resource. That interruption is joined unattributed, behind any fault
// already observed, so it can never be reported as a resource's evidence.
func inspectRuntimeCandidates(ctx context.Context, store *taskdir.Store, candidates inventory.List, fenced bool, binding supervisorref.SupervisorRef, jobs []queuestatus.Job, recording scanread.Mode) error {
	var resultErr error
	observeCandidate := func(kind, id string, inspect func() error) bool {
		if err := ctx.Err(); err != nil {
			resultErr = JoinRuntimeObservation(resultErr, err)
			return false
		}
		err := inspect()
		if err == nil {
			return true
		}
		if RuntimeInterrupted(ctx, err) {
			resultErr = JoinRuntimeObservation(resultErr, err)
			return false
		}
		resultErr = JoinRuntimeObservation(resultErr, &maintenancepolicy.RuntimeMaintenanceError{Kind: kind, ID: id, Cause: RuntimeQuiescenceError(err)})
		return true
	}
	for _, id := range candidates.Tasks {
		if !observeCandidate("task", id, func() error {
			return store.DropRetiredTaskFailure(ctx, id, inspectRuntimeTask(ctx, store, id, fenced, binding, jobs, recording))
		}) {
			return resultErr
		}
	}
	observe := func(observation lifetimeread.ControlLifetimeObservation) error {
		return inspectRuntimeAuxiliary(ctx, observation, fenced)
	}
	for _, id := range candidates.Inspections {
		if !observeCandidate("inspection", id, func() error { return InspectRuntimeInspection(ctx, store, id, fenced, binding, jobs, recording) }) {
			return resultErr
		}
	}
	for _, id := range candidates.Workspaces {
		if !observeCandidate("workspace_operation", id, func() error {
			return workspaceoperation.ObserveLifetimeContext(ctx, store, id, recording.ControlReading(), observe)
		}) {
			return resultErr
		}
	}
	return resultErr
}

// RuntimeInterrupted admits a candidate failure as the observation's own
// interruption only when the caller's context has ended and every cause is
// that interruption or a busy resource. A failure with any other cause stays
// attributed to its resource.
func RuntimeInterrupted(ctx context.Context, err error) bool {
	if ctx.Err() == nil {
		return false
	}
	_, interrupted := maintenancepolicy.MaintenanceInterruption(err)
	return interrupted
}

func inspectRuntimeTask(ctx context.Context, store *taskdir.Store, id string, fenced bool, binding supervisorref.SupervisorRef, jobs []queuestatus.Job, recording scanread.Mode) error {
	observation, err := recording.TaskClosure(ctx, store, id)
	if err != nil {
		return err
	}
	if observation.MemoRecordFailure != nil {
		// The proof stands; at most acceleration of later scans was lost.
		log.Print(fmt.Errorf("delegate: task %s closure memo not confirmed; its proven closure stands: %w", id, observation.MemoRecordFailure))
	}
	if observation.Proof != nil {
		return nil
	}
	allowed, permissionErr := inspectEndedTaskPermission(ctx, store, id, binding, jobs, recording)
	if allowed || permissionErr != nil {
		return permissionErr
	}
	if err := inspectTaskAdmissionGuidance(ctx, store, id); err != nil {
		return err
	}
	if fenced {
		preparationOnly, readErr := store.ReadTaskPreparationOnlyContext(ctx, id)
		if readErr != nil {
			return readErr
		}
		if preparationOnly {
			return nil
		}
	}
	switch observation.PendingReason {
	case executionclosure.ConnectorClosureOwnerBusy, executionclosure.ConnectorClosureUnproven:
		return maintenancepolicy.ErrRuntimeQuiescenceBusy
	case executionclosure.ConnectorClosureMissingOwner, executionclosure.ConnectorClosurePartialEvidence:
		return task.ErrEvidenceFault
	}
	return task.ErrEvidenceFault
}

func inspectRuntimeAuxiliary(ctx context.Context, observation lifetimeread.ControlLifetimeObservation, fenced bool) error {
	_, err := guardianclosure.ReadAuxiliaryClosureProof(ctx, observation.Records)
	if err == nil {
		if !observation.OwnerPresent {
			return fmt.Errorf("%w: auxiliary lifetime owner inode is missing", task.ErrEvidenceFault)
		}
		return nil
	}
	pending := prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, guardianclosure.ErrProofPending) })
	if pending && fenced && observation.PreparationOnly {
		return nil
	}
	return err
}

func RuntimeQuiescenceError(err error) error {
	if err == nil || taskdir.CleanupFault(err) {
		return err
	}
	if prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, task.ErrLockBusy) || errors.Is(cause, guardianclosure.ErrProofPending)
	}) {
		return errors.Join(maintenancepolicy.ErrRuntimeQuiescenceBusy, err)
	}
	return err
}

// JoinRuntimeObservation retains every cause and orders them so the first
// attributed cause has the highest precedence: a fault, then an interruption,
// then a busy resource. An interruption never displaces an observed fault.
func JoinRuntimeObservation(previous, current error) error {
	if current == nil {
		return previous
	}
	if previous == nil {
		return current
	}
	if runtimeObservationPrecedence(current) > runtimeObservationPrecedence(previous) {
		return errors.Join(current, previous)
	}
	if runtimeObservationPrecedence(current) == runtimeObservationFault {
		// Preserve the established order among faults: the latest first.
		return errors.Join(current, previous)
	}
	return errors.Join(previous, current)
}

const (
	runtimeObservationBusy = iota
	runtimeObservationInterrupted
	runtimeObservationFault
)

// runtimeObservationPrecedence classifies a whole observation. A joined
// observation is ordered, so its classification is that of its first cause.
func runtimeObservationPrecedence(err error) int {
	if maintenancepolicy.MaintenanceBusy(err) {
		return runtimeObservationBusy
	}
	if _, interrupted := maintenancepolicy.MaintenanceInterruption(err); interrupted {
		return runtimeObservationInterrupted
	}
	return runtimeObservationFault
}

func InspectRuntimeInspection(ctx context.Context, store *taskdir.Store, id string, fenced bool, binding supervisorref.SupervisorRef, jobs []queuestatus.Job, recording scanread.Mode) error {
	var saved supervisorref.SupervisorRef
	var label string
	var permissionNeeded bool
	var queueValidated bool
	observe := func(observation inspectionop.MaintenanceObservation) error {
		required, err := inspectInspectionObservation(ctx, id, fenced, queueValidated, observation)
		if required {
			saved, label, permissionNeeded = observation.Supervisor, observation.Label, true
		}
		return err
	}
	err := inspectionop.ObserveMaintenanceContext(ctx, store, id, inspectionmaintenance.MaintenanceQueue{}, processwatch.NativeObservation{}, recording.ControlReading(), observe)
	if err != nil || !permissionNeeded {
		return err
	}
	queue, err := inspectionqueue.Read(ctx, store, saved, binding, label, jobs, recording)
	if err != nil {
		return err
	}
	queueValidated = true
	return inspectionop.ObserveMaintenanceContext(ctx, store, id, queue, processwatch.NativeObservation{}, recording.ControlReading(), observe)
}

func inspectTaskAdmissionGuidance(ctx context.Context, store *taskdir.Store, id string) error {
	td, openErr := store.OpenTask(id)
	if openErr != nil {
		return openErr
	}
	admissionOnly, admissionErr := td.ReadAdmissionOnlyContext(ctx)
	admissionErr = errors.Join(admissionErr, td.Close())
	if admissionErr != nil {
		return admissionErr
	}
	if admissionOnly {
		assessment := maintenancepolicy.MaintenanceAssessment{Readiness: "blocked", ActiveWork: "none", FirstBlocker: &maintenancepolicy.MaintenanceBlocker{Kind: "task", TaskID: id, ReasonCode: "admission_only_unlaunched", NextAction: "cancel_task"}}
		return &maintenancepolicy.MaintenanceError{Assessment: assessment, Cause: maintenancepolicy.ErrRuntimeQuiescenceBusy}
	}
	return nil
}

func inspectInspectionObservation(ctx context.Context, id string, fenced, queueValidated bool, observation inspectionop.MaintenanceObservation) (bool, error) {
	if observation.HistoricalExit || observation.Permission {
		return false, nil
	}
	err := inspectRuntimeAuxiliary(ctx, observation.Lifetime, false)
	if err == nil || !errors.Is(err, guardianclosure.ErrProofPending) {
		return false, err
	}
	if observation.RecoveryPending {
		return false, err
	}
	if observation.Disposition != nil {
		if queueValidated {
			return false, task.ErrEvidenceFault
		}
		return true, nil
	}
	if observation.Lifetime.PreparationOnly {
		if !fenced {
			return false, err
		}
		reason, action := "recovery_required", "run_supervisor_ensure_owner"
		if time.Now().Before(observation.Deadline) {
			reason, action = "awaiting_deadline", "wait_for_legacy_work"
		}
		return false, maintenancepolicy.AuxiliaryMaintenancePending("inspection", id, reason, action)
	}
	if observation.SettlementEligible {
		if !queueValidated {
			return true, nil
		}
		return false, maintenancepolicy.AuxiliaryMaintenancePending("inspection", id, "inspection_closure_unproven", "settle_inspection")
	}
	return false, &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: id, FactKind: "evidence", Name: "worker-observation.json", ReasonCode: "inspection_exit_unobservable", NextAction: "human_review_operation", Cause: task.ErrEvidenceFault}
}

func inspectEndedTaskPermission(ctx context.Context, store *taskdir.Store, id string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job, recording scanread.Mode) (bool, error) {
	for _, job := range jobs {
		if job.Label == nil || *job.Label != "delegate:"+store.RootID+":"+id || job.State != queueprotocol.StateEnded {
			continue
		}
		td, openErr := store.OpenTask(id)
		if openErr != nil {
			return false, prooferr.Classify(task.ErrEvidenceFault, openErr)
		}
		allowed, dispositionErr := dispositionpermission.InspectTaskMaintenancePermission(ctx, store, td, binding, job, recording)
		dispositionErr = errors.Join(dispositionErr, td.Close())
		if allowed || dispositionErr != nil {
			return allowed, dispositionErr
		}
	}
	return false, nil
}

// ReadAuxiliaryIDs lists canonical inspection and workspace IDs for rowless
// preparation. Task enumeration belongs only to the full runtime scan.
func ReadAuxiliaryIDs(ctx context.Context, store *taskdir.Store) (inspections, workspaces []string, err error) {
	candidates, err := inventory.Read(ctx, store, false)
	return candidates.Inspections, candidates.Workspaces, err
}
