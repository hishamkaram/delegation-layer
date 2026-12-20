package taskdir

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimewinner"
)

var errMissingLifetimeLaunchPermissionCallback = errors.New("missing lifetime launch permission callback")

// ReadLifetimeUnlaunchedContext reads the auxiliary launch fence and
// validates that no native lifetime record contradicts it.
func (l *ControlLifetime) ReadLifetimeUnlaunchedContext(ctx context.Context) (*lifetimerecord.LifetimeUnlaunchedRecord, error) {
	if err := validateControlLifetimeUnlaunched(l, false); err != nil {
		return nil, err
	}
	return ControlValue(l.reader(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeUnlaunchedRecord, error) {
		return readControlLifetimeUnlaunchedTx(tx, l)
	})
}

// SealLifetimeUnlaunchedContext creates the one auxiliary launch fence after
// the immutable operation deadline. The owner lease is acquired first and
// held through the canonical control transaction so a live guardian cannot
// race native intent publication.
func (l *ControlLifetime) SealLifetimeUnlaunchedContext(ctx context.Context) (*lifetimerecord.LifetimeUnlaunchedRecord, error) {
	return l.sealLifetimeUnlaunchedContextWithNow(ctx, time.Now)
}

func (l *ControlLifetime) sealLifetimeUnlaunchedContextWithNow(ctx context.Context, now func() time.Time) (result *lifetimerecord.LifetimeUnlaunchedRecord, resultErr error) {
	if err := validateControlLifetimeUnlaunched(l, true); err != nil {
		return nil, err
	}
	if now == nil {
		return nil, task.ErrInvalidPermit
	}
	owner, err := l.control.TryAcquireLifetimeOwnerContext(ctx)
	if owner != nil {
		defer func() { resultErr = owner.ReleaseWithError(resultErr) }()
	}
	if err != nil {
		return nil, err
	}

	// The fence is returned only once the transaction proved it. The error
	// keeps every cause, including a sentinel decided before a failed proof,
	// so prooferr.ErrUncertainDurability stays visible.
	return ControlValue(l.writer(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeUnlaunchedRecord, error) {
		return sealControlLifetimeUnlaunchedTx(tx, l, now)
	})
}

// WithLifetimeLaunchPermissionContext gives a caller one canonical lock
// boundary for its receipt/start guard. The callback cannot run after either
// the unlaunched fence or native termination has become authoritative.
func (l *ControlLifetime) WithLifetimeLaunchPermissionContext(ctx context.Context, callback func(*ControlTransaction) error) error {
	return l.WithLifetimeLaunchPermissionOrReplayContext(ctx, nil, callback)
}

// WithLifetimeLaunchPermissionOrReplayContext permits exact readback of an
// existing immutable fact after closure. Only an absent fact may reach create,
// and create remains fenced by the shared native/unlaunched completion gate.
func (l *ControlLifetime) WithLifetimeLaunchPermissionOrReplayContext(ctx context.Context, replay, create func(*ControlTransaction) error) error {
	if err := validateControlLifetimeUnlaunched(l, true); err != nil {
		return err
	}
	if create == nil {
		return errMissingLifetimeLaunchPermissionCallback
	}
	return withControlLifetimeTransactionContext(ctx, l.control, func(tx *ControlTransaction) error {
		if replay != nil {
			err := replay(tx)
			if err == nil || !task.RecordAbsent(err) {
				return err
			}
		}
		if err := rejectLifetimeLaunchPermissionTx(tx, l); err != nil {
			return err
		}
		return create(tx)
	})
}

func validateControlLifetimeUnlaunched(l *ControlLifetime, writing bool) error {
	if err := l.validateLifetimeOperation(writing); err != nil {
		return err
	}
	return l.identity.ValidateAuxiliary()
}

func sealControlLifetimeUnlaunchedTx(tx *ControlTransaction, l *ControlLifetime, now func() time.Time) (*lifetimerecord.LifetimeUnlaunchedRecord, error) {
	existing, readErr := readControlLifetimeUnlaunchedTx(tx, l)
	if readErr == nil {
		return existing, nil
	}
	if !task.RecordAbsent(readErr) {
		return nil, readErr
	}
	if err := ensureNoNativeLifetimeRecordsTx(tx, l); err != nil {
		return nil, err
	}
	observedAt := now()
	candidate, err := l.identity.Unlaunched(observedAt)
	if err != nil {
		return nil, err
	}
	created, putErr := tx.Put(controlpath.UnlaunchedName, candidate)
	if created && putErr == nil {
		return &candidate, nil
	}
	winner, winnerErr := readControlLifetimeUnlaunchedTx(tx, l)
	if winnerErr != nil {
		return nil, errors.Join(putErr, winnerErr)
	}
	if !lifetimewinner.Unlaunched(*winner, candidate) {
		// A losing write that is itself uncertain decides no mismatch.
		return nil, prooferr.Classify(tx.Refuse(taskfault.ErrIdentityMismatch), putErr)
	}
	return winner, putErr
}

func readControlLifetimeUnlaunchedTx(tx *ControlTransaction, l *ControlLifetime) (*lifetimerecord.LifetimeUnlaunchedRecord, error) {
	var record lifetimerecord.LifetimeUnlaunchedRecord
	if err := tx.Read(controlpath.UnlaunchedName, &record); err != nil {
		return nil, refuseControlLifetimeReadTx(tx, controlpath.UnlaunchedName, err)
	}
	if err := l.identity.ValidateUnlaunched(record); err != nil {
		return nil, tx.Refuse(err)
	}
	if err := tx.Verify(controlpath.UnlaunchedName, record); err != nil {
		return nil, err
	}
	if err := ensureNoNativeLifetimeRecordsTx(tx, l); prooferr.ContextInterruptionOnly(err) || errors.Is(err, prooferr.ErrUncertainDurability) {
		return nil, err
	} else if err != nil {
		return nil, tx.Refuse(prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("unlaunched fence conflicts with native lifetime state: %w", err)))
	}
	return &record, nil
}

func rejectLifetimeLaunchPermissionTx(tx *ControlTransaction, l *ControlLifetime) error {
	fence, err := readControlLifetimeUnlaunchedTx(tx, l)
	if err == nil {
		if fence == nil {
			return tx.Refuse(fmt.Errorf("%w: unlaunched reader returned nil record", task.ErrEvidenceFault))
		}
		return tx.Refuse(lifetimerecord.ErrLifetimeUnlaunched)
	}
	if !task.RecordAbsent(err) {
		return err
	}
	completion, completionErr := readControlLifetimeWorkerWaitTx(tx, l)
	if completionErr == nil && lifetimerecord.LifetimeWorkerWaitProvesAbsence(completion) {
		return tx.Refuse(task.ErrTerminalTask)
	}
	if completionErr != nil && !task.RecordAbsent(completionErr) {
		return completionErr
	}
	termination, terminationErr := readControlLifetimeTerminationPresenceTx(tx, l)
	if terminationErr == nil {
		if termination == nil || !termination.ScopeEmpty {
			return tx.Refuse(fmt.Errorf("%w: termination reader returned invalid record", task.ErrEvidenceFault))
		}
		return tx.Refuse(task.ErrTerminalTask)
	}
	if !task.RecordAbsent(terminationErr) {
		return terminationErr
	}
	return nil
}

func ensureNoNativeLifetimeRecordsTx(tx *ControlTransaction, l *ControlLifetime) error {
	if _, err := readControlLifetimeIntentTx(tx, l); err == nil {
		return tx.Refuse(fmt.Errorf("%w: lifetime intent already exists", task.ErrAlreadyStarted))
	} else if !task.RecordAbsent(err) {
		return err
	}
	if _, _, err := readControlLifetimeRegistrationTx(tx, l); err == nil {
		return tx.Refuse(fmt.Errorf("%w: lifetime registration already exists", task.ErrAlreadyStarted))
	} else if !task.RecordAbsent(err) {
		return err
	}
	if _, err := readControlLifetimeWorkerTx(tx, l); err == nil {
		return tx.Refuse(fmt.Errorf("%w: lifetime worker already exists", task.ErrAlreadyStarted))
	} else if !task.RecordAbsent(err) {
		return err
	}
	if _, err := readControlLifetimeWorkerWaitTx(tx, l); err == nil {
		return tx.Refuse(fmt.Errorf("%w: lifetime worker Wait already exists", task.ErrAlreadyStarted))
	} else if !task.RecordAbsent(err) {
		return err
	}
	if _, err := readControlLifetimeTerminationPresenceTx(tx, l); err == nil {
		return tx.Refuse(task.ErrTerminalTask)
	} else if !task.RecordAbsent(err) {
		return err
	}
	return rejectOrphanedLifetimeLaunchesTx(tx, l)
}

// rejectOrphanedLifetimeLaunchesTx refuses an operation that already holds any
// launch record, at any inventoried sequence. The lowest record is validated
// and verified so a foreign or corrupt record keeps its own identity.
func rejectOrphanedLifetimeLaunchesTx(tx *ControlTransaction, l *ControlLifetime) error {
	sequences, refusal, err := tx.lifetimeLaunchSequences()
	if refusal != nil {
		return errors.Join(tx.Refuse(refusal), err)
	}
	if err != nil || len(sequences) == 0 {
		return err
	}
	var record lifetimerecord.LifetimeLaunchRecord
	name := controlpath.LaunchName(sequences[0])
	if err = tx.Read(name, &record); err != nil {
		return refuseInventoriedLifetimeLaunchReadTx(tx, name, err)
	}
	if err = lifetimerecord.ValidateLifetimeLaunchRecord(&record); err != nil {
		return tx.Refuse(err)
	}
	if record.RootID != l.identity.RootID || record.TaskID != l.identity.OperationID {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	if err = tx.Verify(name, record); err != nil {
		return err
	}
	return tx.Refuse(fmt.Errorf("%w: lifetime launch record already exists", task.ErrAlreadyStarted))
}

func readControlLifetimeTerminationPresenceTx(tx *ControlTransaction, l *ControlLifetime) (*lifetimerecord.LifetimeTerminationRecord, error) {
	var record lifetimerecord.LifetimeTerminationRecord
	if err := tx.Read(controlpath.TerminationName, &record); err != nil {
		return nil, refuseControlLifetimeReadTx(tx, controlpath.TerminationName, err)
	}
	if err := lifetimerecord.ValidateLifetimeTerminationRecord(&record); err != nil {
		return nil, tx.Refuse(err)
	}
	registration, registrationDigest, err := readControlLifetimeRegistrationTx(tx, l)
	if err != nil {
		return nil, refuseLifetimeDependencyTx(tx, err, lifetimefault.Validation)
	}
	launches, err := readControlLifetimeLaunchesTx(tx, l, registrationDigest)
	if err != nil {
		return nil, refuseLifetimeDependencyTx(tx, err, lifetimefault.Validation)
	}
	if err := l.identity.ValidateTermination(record, registrationDigest, launches); err != nil {
		return nil, tx.Refuse(err)
	}
	if err := tx.Verify(controlpath.TerminationName, record); err != nil {
		return nil, err
	}
	if registration == nil {
		return nil, tx.Refuse(task.ErrEvidenceFault)
	}
	return &record, nil
}
