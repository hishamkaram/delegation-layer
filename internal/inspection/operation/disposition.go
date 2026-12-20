package operation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/inventory"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/maintenanceclaims"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/receiptread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"

	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/facterr"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/queuematch"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/settlementnative"
)

// withMaintenanceOwner uses only an existing inode. Creating an exclusion
// would not establish that the original guardian has released its authority.
func (o *Operation) withMaintenanceOwner(ctx context.Context, action func() error) (resultErr error) {
	if o == nil || o.control == nil || ctx == nil {
		return task.ErrInvalidPermit
	}
	owner, present, err := o.control.TryAcquireExistingLifetimeOwnerContext(ctx)
	if owner != nil {
		defer func() { resultErr = owner.ReleaseWithError(resultErr) }()
	}
	if err != nil {
		return err
	}
	if !present {
		return facterr.Evidence(o.request.IdentityID(), ".lifetime-owner.lock", "missing_evidence_record", task.ErrEvidenceFault)
	}
	return action()
}

func (o *Operation) maintenanceSubjectTx(ctx context.Context, tx *taskdir.ControlTransaction, pin taskdir.RootPin, ownerPresent bool) (subject settlementrecord.MaintenanceDispositionSubject, evidence lifetimeclosure.LifetimeEvidence, resultErr error) {
	subject, evidence, resultErr = o.maintenanceSnapshotTx(ctx, tx, pin, ownerPresent)
	if resultErr != nil {
		return subject, evidence, resultErr
	}
	return subject, evidence, settlement.RequireCooperative(o.request.IdentityID(), evidence)
}

// maintenanceSnapshotTx validates the shared evidence and immutable inventory.
// Recovery and settlement use this same snapshot; settlement adds its narrower
// cooperative-worker and current-native-absence requirements.
func (o *Operation) maintenanceSnapshotTx(ctx context.Context, tx *taskdir.ControlTransaction, pin taskdir.RootPin, ownerPresent bool) (subject settlementrecord.MaintenanceDispositionSubject, evidence lifetimeclosure.LifetimeEvidence, resultErr error) {
	if !ownerPresent {
		return subject, evidence, facterr.Evidence(o.request.IdentityID(), ".lifetime-owner.lock", "missing_evidence_record", task.ErrEvidenceFault)
	}
	if err := o.validateMaintenanceSubjectRootTx(ctx, tx, pin); err != nil {
		return subject, evidence, err
	}
	lifetime, err := o.controlLifetime(false)
	if err != nil {
		return subject, evidence, err
	}
	records, err := lifetime.TransactionReader(tx)
	if err != nil {
		return subject, evidence, err
	}
	evidence, err = readMaintenanceLifetimeEvidence(ctx, o.request.IdentityID(), records)
	if err != nil {
		return subject, evidence, err
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil {
		return subject, evidence, err
	}
	if closure.Closed() {
		return subject, evidence, tx.Refuse(fmt.Errorf("%w: canonical inspection closure already exists", task.ErrTerminalTask))
	}
	if evidence.Intent == nil {
		return subject, evidence, tx.Refuse(facterr.Evidence(o.request.IdentityID(), controlpath.IntentName, "missing_evidence_record", task.ErrEvidenceFault))
	}
	if _, _, err = o.completionSubject().ForMaintenance(tx); err != nil {
		return subject, evidence, err
	}
	if err = maintenanceclaims.Validate(tx, o.request.IdentityID(), o.digest); err != nil {
		return subject, evidence, err
	}
	digest, err := inventory.Digest(tx, o.request.IdentityID())
	if err != nil {
		return subject, evidence, err
	}
	subject = settlementrecord.MaintenanceDispositionSubject{RootID: pin.RootID(), RootDevice: pin.Device(), RootInode: pin.Inode(), OperationID: o.request.IdentityID(), RequestSHA256: o.digest, EvidenceSHA256: digest, BootID: evidence.Intent.BootID, Permission: taskdisposition.OperatorPermissionSupervisorMaintenance}
	return subject, evidence, nil
}

func (o *Operation) requireMaintenanceQueue(ctx context.Context, queue settlementrecord.MaintenanceQueue) error {
	return queuematch.Require(o.request.Label, queue, func() (contract.ReceiptRecord, error) {
		return taskdir.ControlValue(o.tryReader(ctx), func(tx *taskdir.ControlTransaction) (contract.ReceiptRecord, error) {
			return receiptread.Read(tx, o.digest)
		})
	})
}

func (o *Operation) requireMaintenanceNative(ctx context.Context, subject settlementrecord.MaintenanceDispositionSubject, evidence lifetimeclosure.LifetimeEvidence, queue settlementrecord.MaintenanceQueue, native settlementnative.OperatorDispositionNative) error {
	if err := o.requireMaintenanceQueue(ctx, queue); err != nil {
		return err
	}
	return settlement.RequireNative(ctx, subject, evidence, native)
}

// PrepareMaintenanceDispositionContext is read-only. Its caller retains the
// current supervisor generation exclusion and validates the queue mapping.
// It reads through the handle's mode: a report handle proves nothing, and a
// subject or challenge is returned only when every read succeeded.
func (o *Operation) PrepareMaintenanceDispositionContext(ctx context.Context, pin taskdir.RootPin, queue settlementrecord.MaintenanceQueue, native settlementnative.OperatorDispositionNative) (settlementrecord.MaintenanceDispositionSubject, string, error) {
	var subject settlementrecord.MaintenanceDispositionSubject
	var challenge string
	err := o.withMaintenanceOwner(ctx, func() error {
		snapshot, err := taskdir.ControlValue(o.tryReader(ctx), func(tx *taskdir.ControlTransaction) (maintenanceSnapshot, error) {
			read, evidence, readErr := o.maintenanceSubjectTx(ctx, tx, pin, true)
			if readErr != nil {
				return maintenanceSnapshot{}, readErr
			}
			return maintenanceSnapshot{subject: &read, evidence: evidence}, nil
		})
		if err != nil {
			return err
		}
		read, evidence := *snapshot.subject, snapshot.evidence
		if err = o.requireMaintenanceNative(ctx, read, evidence, queue, native); err != nil {
			return err
		}
		prepared, err := settlementrecord.MaintenanceDispositionChallenge(read)
		if err != nil {
			return err
		}
		subject, challenge = read, prepared
		return nil
	})
	if err != nil {
		return settlementrecord.MaintenanceDispositionSubject{}, "", err
	}
	return subject, challenge, nil
}

// ConfirmMaintenanceDispositionContext is the only disposition writer. A
// matching winner is historical evidence, never a current maintenance grant.
func (o *Operation) ConfirmMaintenanceDispositionContext(ctx context.Context, pin taskdir.RootPin, queue settlementrecord.MaintenanceQueue, challenge string, native settlementnative.OperatorDispositionNative) (winner *settlementrecord.MaintenanceDispositionRecord, resultErr error) {
	if err := o.requireActing(); err != nil {
		return nil, err
	}
	if err := taskdigest.ValidateSHA256(challenge); err != nil {
		return nil, err
	}
	resultErr = o.withMaintenanceOwner(ctx, func() error {
		var err error
		winner, err = o.confirmMaintenanceOwned(ctx, pin, queue, challenge, native)
		return err
	})
	return winner, resultErr
}

// confirmMaintenanceOwned returns a winner only after the transaction that
// read it proved it. A proven winner keeps beside it a challenge conflict or
// the cause of its own write's lost acknowledgement; a failed proof returns
// none, but keeps beside it its own write's independent fault.
func (o *Operation) confirmMaintenanceOwned(ctx context.Context, pin taskdir.RootPin, queue settlementrecord.MaintenanceQueue, challenge string, native settlementnative.OperatorDispositionNative) (*settlementrecord.MaintenanceDispositionRecord, error) {
	var subject settlementrecord.MaintenanceDispositionSubject
	var evidence lifetimeclosure.LifetimeEvidence
	var existing *settlementrecord.MaintenanceDispositionRecord
	var conflict error
	err := o.control.TryWithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		var readErr error
		existing, readErr = (inspectionMaintenanceReader{operation: o, pin: pin, ownerPresent: true}).readDispositionTx(ctx, tx)
		if readErr != nil {
			return readErr
		}
		if existing != nil {
			conflict = requireMatchingMaintenanceChallenge(existing, challenge)
			return nil
		}
		subject, evidence, readErr = o.maintenanceSubjectTx(ctx, tx, pin, true)
		return readErr
	})
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, conflict
	}
	actual, err := settlementrecord.MaintenanceDispositionChallenge(subject)
	if err != nil {
		return nil, err
	}
	if actual != challenge {
		return nil, fmt.Errorf("%w: stale inspection settlement challenge", taskfault.ErrIdentityMismatch)
	}
	if err = o.requireMaintenanceNative(ctx, subject, evidence, queue, native); err != nil {
		return nil, err
	}
	var winner *settlementrecord.MaintenanceDispositionRecord
	var writeErr error
	err = o.control.TryWithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		after, _, readErr := o.maintenanceSubjectTx(ctx, tx, pin, true)
		if readErr != nil {
			return readErr
		}
		// Prove the reread subject before deciding from it: a changed subject
		// is a stale challenge only once proven. A failed proof here means no
		// write was attempted, so it is not the ambiguous write the commit
		// replays.
		if proofErr := tx.Prove(); proofErr != nil {
			return proofErr
		}
		if after != subject {
			return tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		committed, commitErr := commitMaintenanceDispositionTx(tx, subject, challenge)
		if committed == nil {
			return commitErr
		}
		winner, writeErr = committed, commitErr
		return nil
	})
	if err != nil {
		// The winner was read over an unproven transaction and is withheld;
		// its write's own fault, such as a failed staged cleanup, is
		// independent of the proof and is reported beside it.
		return nil, errors.Join(err, writeErr)
	}
	return winner, writeErr
}

func requireMatchingMaintenanceChallenge(record *settlementrecord.MaintenanceDispositionRecord, challenge string) error {
	if record.Challenge != challenge {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func commitMaintenanceDispositionTx(tx *taskdir.ControlTransaction, subject settlementrecord.MaintenanceDispositionSubject, challenge string) (*settlementrecord.MaintenanceDispositionRecord, error) {
	candidate := settlementrecord.MaintenanceDispositionRecord{SchemaVersion: task.SchemaVersion, Subject: subject, Challenge: challenge, ConfirmedAt: contract.CanonicalNow(time.Now())}
	_, writeErr := tx.Put(recordname.Disposition, candidate)
	var record settlementrecord.MaintenanceDispositionRecord
	readErr := tx.Read(recordname.Disposition, &record)
	if task.RecordAbsent(readErr) {
		// This authoritative absence permits one replay of this exact candidate.
		_, retryErr := tx.Put(recordname.Disposition, candidate)
		writeErr = errors.Join(writeErr, retryErr)
		readErr = tx.Read(recordname.Disposition, &record)
	}
	if readErr != nil {
		return nil, errors.Join(writeErr, readErr)
	}
	if err := settlementrecord.ValidateMaintenanceDisposition(&record); err != nil {
		return nil, errors.Join(writeErr, err)
	}
	if record != candidate {
		return nil, prooferr.Classify(task.ErrInvariantFault, writeErr)
	}
	return &record, writeErr
}

// ReadMaintenanceDispositionContext validates immutable evidence only. A caller
// must still observe the current queue and native identities before maintenance.
func (o *Operation) ReadMaintenanceDispositionContext(ctx context.Context, pin taskdir.RootPin) (*settlementrecord.MaintenanceDispositionRecord, error) {
	var record *settlementrecord.MaintenanceDispositionRecord
	err := o.withMaintenanceOwner(ctx, func() error {
		read, readErr := taskdir.ControlValue(o.tryReader(ctx), func(tx *taskdir.ControlTransaction) (savedDisposition, error) {
			var saved settlementrecord.MaintenanceDispositionRecord
			if err := tx.Read(recordname.Disposition, &saved); err != nil {
				return savedDisposition{}, err
			}
			if err := settlementrecord.ValidateMaintenanceDisposition(&saved); err != nil {
				return savedDisposition{}, err
			}
			subject, _, err := o.maintenanceSubjectTx(ctx, tx, pin, true)
			if err != nil {
				return savedDisposition{}, err
			}
			return savedDisposition{record: &saved, current: saved.Subject == subject}, nil
		})
		if readErr != nil {
			return readErr
		}
		// The changed evidence is decided only once the reads are proven.
		if !read.current {
			return fmt.Errorf("%w: inspection settlement evidence changed", taskfault.ErrIdentityMismatch)
		}
		record = read.record
		return nil
	})
	if err != nil {
		return nil, err
	}
	return record, nil
}

// savedDisposition is a saved disposition and whether its subject matches
// the current evidence, as one transaction read them.
type savedDisposition struct {
	record  *settlementrecord.MaintenanceDispositionRecord
	current bool
}

func (o *Operation) validateMaintenanceSubjectRootTx(ctx context.Context, tx *taskdir.ControlTransaction, pin taskdir.RootPin) error {
	if o.store == nil || pin.RootID() != o.request.RootID {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	current, err := o.store.PinRootContext(ctx)
	if err != nil {
		// The pin's native fault survives a failed proof of the records
		// read before it; its identity or unsafe-metadata finding does not.
		return tx.IndependentNative(err)
	}
	if !current.Equal(pin) {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	_, digest, _, err := readOperationRequestTx(ctx, tx, o.store, o.request.IdentityID())
	if err != nil {
		return err
	}
	if digest != o.digest {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return nil
}
