package recovery

import (
	"context"
	"errors"
	"fmt"

	guardiancontainment "github.com/hishamkaram/delegation-layer/internal/guardian/containment"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

type (
	lifetimeTerminationWriter func(context.Context, string) (*lifetimerecord.LifetimeTerminationRecord, error)
	lifetimeAbsenceWriter     func(context.Context, lifetimerecord.LifetimeAbsenceProof, string) (*lifetimerecord.LifetimeWorkerWaitRecord, error)
)

// RecoveryRecords is the record port shared by task and auxiliary recovery.
type RecoveryRecords interface {
	RecordLifetimeTerminationContext(context.Context, string) (*lifetimerecord.LifetimeTerminationRecord, error)
	RecordLifetimeWorkerAbsenceContext(context.Context, lifetimerecord.LifetimeAbsenceProof, string) (*lifetimerecord.LifetimeWorkerWaitRecord, error)
	LoadDurableLifetimeEvidenceContext(context.Context, lifetimeread.LifetimeEvidenceAccept) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error)
}

// ReconcileRecordsOwned resumes the canonical finalizer from durable evidence.
// The caller must hold the record family's lifetime-owner lease throughout.
// Visible records an earlier owner linked are proven durable as they are
// read, so recovery never acts on evidence that a crash could still remove.
func ReconcileRecordsOwned(ctx context.Context, records RecoveryRecords) error {
	durable, err := records.LoadDurableLifetimeEvidenceContext(ctx, lifetimeread.AcceptLifetimeEvidence)
	if err != nil {
		return err
	}
	evidence, err := durable.Require()
	if err != nil {
		return err
	}
	if _, err = lifetimeclosure.ResolveLifetimeClosure(evidence); err != nil {
		return err
	}
	if evidence.Intent == nil && evidence.Registration == nil {
		return task.ErrEvidenceFault
	}
	return reconcileOwnedLifetime(ctx, evidence, records.RecordLifetimeTerminationContext, records.RecordLifetimeWorkerAbsenceContext)
}

// reconcileOwnedLifetime is the single native-lifetime finalization policy for
// ordinary and inspection work. Its caller holds the durable lifetime-owner
// lease for the complete transition.
func reconcileOwnedLifetime(ctx context.Context, evidence lifetimeclosure.LifetimeEvidence, recordTermination lifetimeTerminationWriter, recordAbsence lifetimeAbsenceWriter) error {
	if ctx == nil {
		return context.Canceled
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil {
		return err
	}
	if closure.Closed() {
		return nil
	}
	if evidence.Intent == nil && evidence.Registration == nil {
		return nil
	}
	bootID, err := bootid.Current()
	if err != nil {
		return err
	}
	if evidence.Registration == nil {
		if err = reconcileUnregisteredLifetimeIntent(ctx, evidence.Intent, bootID); err != nil {
			return err
		}
		proof := lifetimerecord.LifetimeAbsenceUnregisteredDisposed
		if bootid.Compare(evidence.Intent.BootID, bootID) == bootid.Different {
			proof = lifetimerecord.LifetimeAbsencePreviousBoot
		}
		return persistRecoveredLifetimeAbsence(ctx, &evidence, proof, bootID, recordAbsence)
	}
	switch bootid.Compare(evidence.Registration.BootID, bootID) {
	case bootid.Different:
		return reconcileRegisteredPreviousBootLifetime(ctx, &evidence, bootID, recordTermination, recordAbsence)
	case bootid.Unknown:
		return fmt.Errorf("%w: stored boot identity cannot prove native lifetime recovery", task.ErrEvidenceFault)
	case bootid.Same:
		return reconcileCurrentBootLifetime(ctx, &evidence, bootID, recordTermination, recordAbsence)
	}
	return task.ErrEvidenceFault
}

// reconcileRegisteredPreviousBootLifetime records the previous-boot empty-scope
// termination, then completes the worker disposition. A Wait the live guardian
// already recorded stays authoritative; otherwise the previous boot proves the
// worker absent.
func reconcileRegisteredPreviousBootLifetime(ctx context.Context, evidence *lifetimeclosure.LifetimeEvidence, bootID string, recordTermination lifetimeTerminationWriter, recordAbsence lifetimeAbsenceWriter) error {
	if err := reconcilePreviousBootLifetime(ctx, evidence.Termination != nil, func(ctx context.Context, cause string) (*lifetimerecord.LifetimeTerminationRecord, error) {
		record, writeErr := recordTermination(ctx, cause)
		if writeErr == nil {
			evidence.Termination = record
		}
		return record, writeErr
	}); err != nil {
		return err
	}
	if evidence.WorkerWait != nil {
		return requireRecoveredLifetimeClosure(*evidence)
	}
	return persistRecoveredLifetimeAbsence(ctx, evidence, lifetimerecord.LifetimeAbsencePreviousBoot, bootID, recordAbsence)
}

func reconcileCurrentBootLifetime(ctx context.Context, evidence *lifetimeclosure.LifetimeEvidence, bootID string, recordTermination lifetimeTerminationWriter, recordAbsence lifetimeAbsenceWriter) (resultErr error) {
	if evidence.Termination != nil {
		// A genuine durable empty-scope proof already exists. Do not demand
		// ownerless cooperative scope inspection to observe the exact worker.
		return recoverLifetimeWorkerCompletion(ctx, evidence, bootID, recordAbsence)
	}
	scope, refs, err := openRegisteredLifetime(ctx, evidence.Intent, evidence.Registration, evidence.Launches)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, guardiancontainment.ReleaseScopeUncanceled(ctx, scope)) }()
	if err = recoverRegisteredLifetime(ctx, scope, refs, evidence.Registration.Assurance, evidence.Intent != nil, evidence.Worker); err != nil {
		return err
	}
	if err = persistRecoveredLifetimeTermination(ctx, func(ctx context.Context, cause string) (*lifetimerecord.LifetimeTerminationRecord, error) {
		record, writeErr := recordTermination(ctx, cause)
		if writeErr == nil {
			evidence.Termination = record
		}
		return record, writeErr
	}, lifetimerecord.LifetimeTerminationRecovery); err != nil {
		return err
	}
	if err = recoverLifetimeWorkerCompletion(ctx, evidence, bootID, recordAbsence); err != nil {
		return err
	}
	return scope.DestroyEmpty()
}

func recoverLifetimeWorkerCompletion(ctx context.Context, evidence *lifetimeclosure.LifetimeEvidence, bootID string, recordAbsence lifetimeAbsenceWriter) error {
	if evidence.WorkerWait != nil {
		return requireDurableLifetimeWorkerWait(evidence.WorkerWait)
	}
	if evidence.Worker == nil {
		return fmt.Errorf("%w: scope closure cannot prove an unrecorded worker has exited", task.ErrEvidenceFault)
	}
	worker, err := processidentity.NewProcessRef(evidence.Worker.PID, evidence.Worker.ProcessStart)
	if err != nil {
		return err
	}
	if err = processwatch.WaitProcessAbsent(ctx, worker); err != nil {
		return err
	}
	return persistRecoveredLifetimeAbsence(ctx, evidence, lifetimerecord.LifetimeAbsenceExactWorker, bootID, recordAbsence)
}

func persistRecoveredLifetimeAbsence(ctx context.Context, evidence *lifetimeclosure.LifetimeEvidence, proof lifetimerecord.LifetimeAbsenceProof, bootID string, writer lifetimeAbsenceWriter) error {
	if writer == nil {
		return task.ErrEvidenceFault
	}
	completion, err := writer(ctx, proof, bootID)
	if err != nil {
		return err
	}
	if err = lifetimeclosure.ValidateLifetimeCompletionBinding(completion, *evidence); err != nil {
		return err
	}
	evidence.WorkerWait = completion
	return requireRecoveredLifetimeClosure(*evidence)
}

func requireRecoveredLifetimeClosure(evidence lifetimeclosure.LifetimeEvidence) error {
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil {
		return err
	}
	if !closure.Closed() {
		return task.ErrEvidenceFault
	}
	return nil
}

func requireDurableLifetimeWorkerWait(workerWait *lifetimerecord.LifetimeWorkerWaitRecord) error {
	if workerWait == nil {
		return fmt.Errorf("%w: managed worker completion is not durable", task.ErrEvidenceFault)
	}
	return nil
}

func reconcilePreviousBootLifetime(ctx context.Context, terminated bool, recordTermination lifetimeTerminationWriter) error {
	if terminated {
		return nil
	}
	return persistRecoveredLifetimeTermination(ctx, recordTermination, lifetimerecord.LifetimeTerminationPreviousBoot)
}

func reconcileUnregisteredLifetimeIntent(ctx context.Context, intent *lifetimerecord.LifetimeIntentRecord, bootID string) (resultErr error) {
	if intent == nil {
		return nil
	}
	switch bootid.Compare(intent.BootID, bootID) {
	case bootid.Different:
		return nil
	case bootid.Unknown:
		return fmt.Errorf("%w: stored boot identity cannot prove planned-scope recovery", task.ErrEvidenceFault)
	case bootid.Same:
	}
	plan, err := lifetimeplan.NewPlan(lifetimebackend.Kind(intent.ScopeKind), lifetimebackend.Assurance(intent.Assurance), intent.ScopePlan)
	if err != nil {
		return err
	}
	scope, err := lifetime.OpenPreparedContext(ctx, plan)
	if errors.Is(err, scopeerr.ErrScopeAbsent) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, guardiancontainment.ReleaseScopeUncanceled(ctx, scope)) }()
	return guardiancontainment.DisposeUnregistered(ctx, scope, plan.Assurance())
}

func recoverRegisteredLifetime(ctx context.Context, scope guardiancontainment.FinalizationScope, refs []launchidentity.LaunchRef, assurance string, hasIntent bool, worker *lifetimerecord.LifetimeWorkerRecord) error {
	if !hasIntent {
		return recoverLifetimeScope(ctx, scope, refs, assurance)
	}
	if assurance != lifetimerecord.LifetimeAssuranceExact {
		// A cooperative scope has no identity-bound way to rule out a launch
		// between registration and worker acknowledgement. Clean durable launch
		// identities and wait for the exact worker when one exists, then fail
		// closed without terminal evidence.
		cleanupErr := recoverLifetimeScope(ctx, scope, refs, assurance)
		var waitErr error
		if worker != nil {
			workerRef, err := processidentity.NewProcessRef(worker.PID, worker.ProcessStart)
			if err != nil {
				waitErr = err
			} else {
				waitErr = processwatch.WaitProcessAbsent(ctx, workerRef)
			}
		}
		return errors.Join(cleanupErr, waitErr)
	}
	if worker == nil {
		empty, err := scope.EmptyContext(ctx, refs)
		if err != nil {
			return err
		}
		if !empty {
			return fmt.Errorf("%w: scope populated before worker acknowledgement", scopeerr.ErrNotEmpty)
		}
		return nil
	}
	workerRef, err := processidentity.NewProcessRef(worker.PID, worker.ProcessStart)
	if err != nil {
		return err
	}
	if err = recoverLifetimeScope(ctx, scope, refs, assurance); err != nil {
		return err
	}
	if err = processwatch.WaitProcessAbsent(ctx, workerRef); err != nil {
		return err
	}
	// The worker could have crossed Start while recovery made its first empty
	// observation. Reconcile once more after its exact identity disappears.
	return recoverLifetimeScope(ctx, scope, refs, assurance)
}

func openRegisteredLifetime(ctx context.Context, intent *lifetimerecord.LifetimeIntentRecord, registration *lifetimerecord.LifetimeRegistrationRecord, launches []lifetimerecord.LifetimeLaunchRecord) (*lifetime.Scope, []launchidentity.LaunchRef, error) {
	if registration == nil {
		return nil, nil, task.ErrEvidenceFault
	}
	ref, err := lifetime.NewRef(lifetimebackend.Kind(registration.ScopeKind), lifetimebackend.Assurance(registration.Assurance), registration.ScopeID)
	if err != nil {
		return nil, nil, err
	}
	var scope *lifetime.Scope
	if intent == nil {
		scope, err = lifetime.OpenContext(ctx, ref)
	} else {
		plan, planErr := lifetimeplan.NewPlan(lifetimebackend.Kind(intent.ScopeKind), lifetimebackend.Assurance(intent.Assurance), intent.ScopePlan)
		if planErr != nil {
			return nil, nil, planErr
		}
		scope, err = lifetime.OpenRegisteredContext(ctx, plan, ref)
	}
	if err != nil {
		return nil, nil, err
	}
	refs := make([]launchidentity.LaunchRef, 0, len(launches))
	for _, launch := range launches {
		launchRef, launchErr := launchidentity.NewLaunchRef(launch.PID, launch.ProcessStart, launch.PGID)
		if launchErr != nil {
			return nil, nil, errors.Join(launchErr, guardiancontainment.ReleaseScopeUncanceled(ctx, scope))
		}
		refs = append(refs, launchRef)
	}
	return scope, refs, nil
}

func persistRecoveredLifetimeTermination(ctx context.Context, writer lifetimeTerminationWriter, cause string) error {
	if writer == nil {
		return task.ErrEvidenceFault
	}
	record, err := writer(ctx, cause)
	if err != nil {
		return err
	}
	if record == nil || !record.ScopeEmpty || record.Cause != cause {
		return task.ErrEvidenceFault
	}
	return nil
}

// OptionalIntent accepts authoritative absence and preserves unreadable evidence.
func OptionalIntent(record *lifetimerecord.LifetimeIntentRecord, err error) (*lifetimerecord.LifetimeIntentRecord, error) {
	if task.RecordAbsent(err) {
		return nil, nil
	}
	return record, err
}

// OptionalRegistration accepts authoritative absence and preserves unreadable evidence.
func OptionalRegistration(record *lifetimerecord.LifetimeRegistrationRecord, err error) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	if task.RecordAbsent(err) {
		return nil, nil
	}
	return record, err
}
