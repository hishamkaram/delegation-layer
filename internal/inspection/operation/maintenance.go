package operation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/evidenceread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/historical"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/preparation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"

	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/facterr"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recoveryroute"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/settlement"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/settlementnative"
)

// MaintenanceObservation is journal-derived evidence, never native closure.
// Lifetime's reader expires with its callback; Disposition alone grants nothing.
type MaintenanceObservation struct {
	Deadline       time.Time
	Supervisor     supervisorref.SupervisorRef
	Label          string
	Lifetime       lifetimeread.ControlLifetimeObservation
	HistoricalExit bool
	Disposition    *settlementrecord.MaintenanceDispositionRecord
	Permission     bool
	// SettlementEligible is derived by the journal's preparation validator and
	// current-boot native observations; it is never permission or closure.
	SettlementEligible bool
	// RecoveryPending identifies valid tracked work for the canonical recovery
	// owner. It never authorizes settlement, process closure or maintenance.
	RecoveryPending bool
	canonicalClosed bool
}

type inspectionMaintenanceReader struct {
	operation    *Operation
	pin          taskdir.RootPin
	ownerPresent bool
	reading      taskdir.ControlReading
	verified     *settlementrecord.MaintenanceDispositionSubject
	eligible     *settlementrecord.MaintenanceDispositionSubject
	recovery     *recoveryroute.Snapshot
}

// maintenanceSnapshot is the maintenance subject and lifetime evidence one
// transaction read, returned only once that transaction is proven. A nil
// subject means the operation has no maintenance subject.
type maintenanceSnapshot struct {
	subject  *settlementrecord.MaintenanceDispositionSubject
	evidence lifetimeclosure.LifetimeEvidence
}

func openMaintenanceOperation(ctx context.Context, store *taskdir.Store, id string, reading taskdir.ControlReading) (*Operation, error) {
	control, err := store.TryOpenInspectionContext(ctx, id)
	if err != nil {
		return nil, err
	}
	read := func(fn func(*taskdir.ControlTransaction) error) error { return control.TryRead(ctx, reading, fn) }
	loaded, err := taskdir.ControlValue(read, func(tx *taskdir.ControlTransaction) (operationRequest, error) {
		return operationRequestOf(readOperationRequestTx(ctx, tx, store, id))
	})
	if err != nil {
		return nil, errors.Join(err, control.CloseWithError(err))
	}
	return &Operation{store: store, control: control, request: loaded.record, digest: loaded.digest, deadline: loaded.deadline, reading: reading}, nil
}

// ObserveMaintenanceContext reads an operation's maintenance state. reading
// says whether the caller reports it or acts on it; only the second proves
// the records durable.
func ObserveMaintenanceContext(ctx context.Context, store *taskdir.Store, id string, queue settlementrecord.MaintenanceQueue, native settlementnative.OperatorDispositionNative, reading taskdir.ControlReading, observe func(MaintenanceObservation) error) (resultErr error) {
	if store == nil || observe == nil {
		return task.ErrInvalidPermit
	}
	op, err := openMaintenanceOperation(ctx, store, id, reading)
	if err != nil {
		return err
	}
	defer func() { resultErr = op.control.CloseWithError(resultErr) }()
	owner, present, err := op.control.TryAcquireExistingLifetimeOwnerContext(ctx)
	if owner != nil {
		defer func() { resultErr = owner.ReleaseWithError(resultErr) }()
	}
	if err != nil {
		return err
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	reader := inspectionMaintenanceReader{operation: op, pin: pin, ownerPresent: present, reading: reading}
	if native != nil {
		if err = reader.verifyMaintenanceState(ctx, native); err != nil {
			return err
		}
	}
	if err = reader.verifyQueue(ctx, queue, native); err != nil {
		return err
	}
	// observe runs over the transaction's records, but its verdict was
	// decided over records proven only when the transaction ends: it is kept
	// as data and returned only once the transaction succeeded.
	read := func(fn func(*taskdir.ControlTransaction) error) error { return op.control.TryRead(ctx, reading, fn) }
	verdict, err := taskdir.ControlValue(read, func(tx *taskdir.ControlTransaction) (observationVerdict, error) {
		observation, readErr := reader.observeTx(ctx, tx)
		if readErr != nil {
			return observationVerdict{}, readErr
		}
		return observationVerdict{err: observe(observation)}, nil
	})
	if err != nil {
		return err
	}
	return verdict.err
}

// observationVerdict is the error an observer decided inside a maintenance
// read, withheld until that read is proven.
type observationVerdict struct {
	err error
}

func (r *inspectionMaintenanceReader) verifyQueue(ctx context.Context, queue settlementrecord.MaintenanceQueue, native settlementnative.OperatorDispositionNative) error {
	if queue.State == "" {
		return nil
	}
	if native == nil {
		return task.ErrInvalidPermit
	}
	if r.eligible == nil {
		return nil
	}
	if err := r.operation.requireMaintenanceQueue(ctx, queue); err != nil {
		return err
	}
	r.verified = r.eligible
	return nil
}

func (r *inspectionMaintenanceReader) verifyMaintenanceState(ctx context.Context, native settlementnative.OperatorDispositionNative) error {
	snapshot, err := taskdir.ControlValue(r.operation.tryReader(ctx), func(tx *taskdir.ControlTransaction) (maintenanceSnapshot, error) {
		observation, readErr := r.observeFactsTx(ctx, tx)
		if readErr != nil || observation.canonicalClosed || observation.HistoricalExit || observation.Lifetime.PreparationOnly {
			return maintenanceSnapshot{}, readErr
		}
		candidate, observed, readErr := r.operation.maintenanceSnapshotTx(ctx, tx, r.pin, r.ownerPresent)
		if readErr != nil {
			return maintenanceSnapshot{}, readErr
		}
		return maintenanceSnapshot{subject: &candidate, evidence: observed}, nil
	})
	if err != nil || snapshot.subject == nil {
		return err
	}
	subject, evidence := snapshot.subject, snapshot.evidence
	recovery, err := recoveryroute.Resolve(*subject, evidence, native)
	if err != nil {
		return err
	}
	if recovery != nil {
		r.recovery = recovery
		return nil
	}
	if err = settlement.RequireCooperative(subject.OperationID, evidence); err != nil {
		return err
	}
	if err = settlement.RequireNative(ctx, *subject, evidence, native); err != nil {
		return err
	}
	r.eligible = subject
	return nil
}

func (r inspectionMaintenanceReader) observeTx(ctx context.Context, tx *taskdir.ControlTransaction) (observation MaintenanceObservation, resultErr error) {
	observation, err := r.observeFactsTx(ctx, tx)
	if err != nil || observation.canonicalClosed || observation.HistoricalExit {
		return observation, err
	}
	if err = r.revalidateEligibilityTx(ctx, tx); err != nil {
		return observation, err
	}
	observation.RecoveryPending = r.recovery != nil
	// A positive previous-boot relation belongs to canonical recovery. An old
	// optional permission (including its physical pin) has no authority here.
	if r.recovery != nil && r.recovery.PreviousBoot {
		return observation, nil
	}
	observation.Disposition, err = r.readDispositionTx(ctx, tx)
	if err != nil {
		return observation, err
	}
	observation.SettlementEligible = r.eligible != nil
	observation.Permission = observation.Disposition != nil && r.verified != nil
	return observation, nil
}

func (r inspectionMaintenanceReader) observeFactsTx(ctx context.Context, tx *taskdir.ControlTransaction) (observation MaintenanceObservation, resultErr error) {
	o := r.operation
	request, digest, deadline, err := readOperationRequestTx(ctx, tx, o.store, o.request.IdentityID())
	if err != nil {
		return observation, err
	}
	lifetime, err := taskdir.NewControlLifetime(o.control, o.store.RootID, request.IdentityID(), lifetimerecord.LifetimeOwnerInspection, digest, deadline)
	if err != nil {
		return observation, err
	}
	records, err := lifetime.TransactionReader(tx)
	if err != nil {
		return observation, err
	}
	evidence, err := readMaintenanceLifetimeEvidence(ctx, request.IdentityID(), records)
	if err != nil {
		return observation, err
	}
	historicalExit, err := historical.Exit(tx, request, evidence, o.completionSubject())
	if err != nil {
		return observation, err
	}
	prepared, err := preparation.Only(tx, request, digest, deadline)
	if err != nil {
		return observation, err
	}
	observation = MaintenanceObservation{Deadline: deadline, Supervisor: request.Binding.Supervisor, Label: request.Label, Lifetime: lifetimeread.ControlLifetimeObservation{Records: records, OwnerPresent: r.ownerPresent, PreparationOnly: prepared}, HistoricalExit: historicalExit}
	proof, err := guardianclosure.ReadAuxiliaryClosureProof(ctx, records)
	if err != nil && !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, guardianclosure.ErrProofPending) }) {
		return observation, err
	}
	observation.canonicalClosed = proof.Closed()
	return observation, nil
}

func (r inspectionMaintenanceReader) revalidateEligibilityTx(ctx context.Context, tx *taskdir.ControlTransaction) error {
	expected := r.eligible
	if expected == nil && r.recovery != nil {
		expected = &r.recovery.Subject
	}
	if expected == nil {
		return nil
	}
	subject, _, err := r.operation.maintenanceSnapshotTx(ctx, tx, r.pin, r.ownerPresent)
	if err != nil {
		return err
	}
	if subject != *expected {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return nil
}

func (r inspectionMaintenanceReader) readDispositionTx(ctx context.Context, tx *taskdir.ControlTransaction) (*settlementrecord.MaintenanceDispositionRecord, error) {
	record, err := evidenceread.Optional[settlementrecord.MaintenanceDispositionRecord](tx, recordname.Disposition)
	if err != nil || record == nil {
		return nil, err
	}
	if err = tx.Verify(recordname.Disposition, *record); err != nil {
		return nil, err
	}
	if err = settlementrecord.ValidateMaintenanceDisposition(record); err != nil {
		return nil, err
	}
	subject, _, err := r.operation.maintenanceSubjectTx(ctx, tx, r.pin, r.ownerPresent)
	if err != nil {
		return nil, err
	}
	if record.Subject != subject || (r.verified != nil && *r.verified != subject) {
		return nil, tx.Refuse(fmt.Errorf("%w: inspection settlement evidence changed", taskfault.ErrIdentityMismatch))
	}
	return record, nil
}

func readMaintenanceLifetimeEvidence(ctx context.Context, id string, records lifetimeread.Reader) (lifetimeclosure.LifetimeEvidence, error) {
	evidence, err := lifetimeread.LoadEvidence(ctx, records)
	if err != nil {
		return evidence, facterr.Evidence(id, "lifetime_identity_bindings", "invalid_evidence_record", err)
	}
	return evidence, nil
}
