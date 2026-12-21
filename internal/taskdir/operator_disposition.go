package taskdir

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/disposition"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/settlementnative"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

const operatorDispositionName = "operator-disposition.json"

// PrepareOperatorDispositionContext observes an exact ended task under all
// existing execution exclusions. Its caller retains the current supervisor
// generation lease and supplies a canonically matched queue observation.
// It never creates a lock, probes write support or persists preparation state.
func (td *TaskDir) PrepareOperatorDispositionContext(ctx context.Context, queue taskdisposition.OperatorDispositionQueue, native settlementnative.OperatorDispositionNative) (subject taskdisposition.OperatorDispositionSubject, challenge string, resultErr error) {
	if err := td.operatorDispositionContext(ctx); err != nil {
		return subject, "", err
	}
	resultErr = td.withTaskObservationExclusionContext(ctx, false, false, func() error {
		var err error
		subject, err = td.operatorDispositionSubjectContext(ctx)
		if err != nil {
			return err
		}
		inspection, err := td.InspectContext(ctx)
		if err != nil {
			return err
		}
		if err = td.requireOperatorDispositionEligibleContext(ctx, subject, queue, native, inspection, ObserveControlReads); err != nil {
			return err
		}
		challenge, err = taskdisposition.OperatorDispositionChallenge(subject)
		return err
	})
	return subject, challenge, resultErr
}

// ConfirmOperatorDispositionContext is the sole sidecar writer. A matching
// immutable winner is returned before clock construction or another write.
// No terminal, native-lifetime or resource record is changed.
func (td *TaskDir) ConfirmOperatorDispositionContext(ctx context.Context, queue taskdisposition.OperatorDispositionQueue, challenge string, native settlementnative.OperatorDispositionNative) (winner *taskdisposition.OperatorDispositionRecord, resultErr error) {
	if err := td.operatorDispositionContext(ctx); err != nil {
		return nil, err
	}
	if err := taskdigest.ValidateSHA256(challenge); err != nil {
		return nil, err
	}
	resultErr = td.withTaskObservationExclusionContext(ctx, false, false, func() error {
		var err error
		winner, err = td.confirmOperatorDispositionWithExclusionContext(ctx, queue, challenge, native)
		return err
	})
	return winner, resultErr
}

// ReadOperatorDispositionContext validates immutable identity only. This
// read grants neither native closure nor permission for maintenance; that
// consumer must recheck owners, the exact ended queue row and native absence.
func (td *TaskDir) ReadOperatorDispositionContext(ctx context.Context) (*taskdisposition.OperatorDispositionRecord, error) {
	if err := td.operatorDispositionContext(ctx); err != nil {
		return nil, err
	}
	pin, err := td.store.PinRootContext(ctx)
	if err != nil {
		return nil, err
	}
	return td.readOperatorDispositionWithPinContext(ctx, pin)
}

func (td *TaskDir) readOperatorDispositionWithPinContext(ctx context.Context, pin RootPin) (*taskdisposition.OperatorDispositionRecord, error) {
	var record taskdisposition.OperatorDispositionRecord
	if err := td.store.readRecordContext(ctx, filepath.Join(td.Dir, operatorDispositionName), &record); err != nil {
		return nil, err
	}
	if err := taskdisposition.ValidateOperatorDispositionRecord(&record); err != nil {
		return nil, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	subject, err := td.operatorDispositionSubjectWithPinContext(ctx, pin)
	if prooferr.ContextInterruptionOnly(err) {
		return nil, err
	}
	if err != nil {
		return nil, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	if err = disposition.Match(record, subject); err != nil {
		return nil, err
	}
	return &record, nil
}

// ReadSupervisorMaintenancePermissionContext is maintenance-specific. Its
// caller validates the current queue mapping under its generation lease; this
// owner revalidates the sidecar and task exclusions through the observation.
func (td *TaskDir) ReadSupervisorMaintenancePermissionContext(ctx context.Context, queue taskdisposition.OperatorDispositionQueue, native settlementnative.OperatorDispositionNative) (allowed bool, resultErr error) {
	return td.supervisorMaintenancePermissionContext(ctx, queue, native, false)
}

// ProveSupervisorMaintenancePermissionContext is the same permission for a
// caller that changes the supervisor on it: the disposition and the lifetime
// records it was checked against are proven durable before it is granted.
func (td *TaskDir) ProveSupervisorMaintenancePermissionContext(ctx context.Context, queue taskdisposition.OperatorDispositionQueue, native settlementnative.OperatorDispositionNative) (allowed bool, resultErr error) {
	return td.supervisorMaintenancePermissionContext(ctx, queue, native, true)
}

func (td *TaskDir) supervisorMaintenancePermissionContext(ctx context.Context, queue taskdisposition.OperatorDispositionQueue, native settlementnative.OperatorDispositionNative, prove bool) (allowed bool, resultErr error) {
	if err := td.operatorDispositionContext(ctx); err != nil {
		return false, err
	}
	// A task without a disposition retains its original policy and error paths.
	_, err := td.store.readBytesContext(ctx, filepath.Join(td.Dir, operatorDispositionName), controlrecord.MaxControlRecordSize)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	resultErr = td.withTaskObservationExclusionContext(ctx, false, false, func() error {
		record, readErr := td.ReadOperatorDispositionContext(ctx)
		if readErr != nil {
			return readErr
		}
		if readErr = td.requireOperatorDispositionNativeContext(ctx, record.Subject, queue, native); readErr != nil {
			return readErr
		}
		if prove {
			if readErr = errors.Join(td.store.acknowledgeDirectory(td.Dir), td.store.acknowledgeDirectory(filepath.Join(td.Dir, lifetimepath.Directory))); readErr != nil {
				return readErr
			}
		}
		allowed = true
		return nil
	})
	return allowed, resultErr
}

func (td *TaskDir) operatorDispositionContext(ctx context.Context) error {
	if ctx == nil || td == nil || td.store == nil {
		return task.ErrInvalidPermit
	}
	return ctx.Err()
}

func (td *TaskDir) operatorDispositionSubjectContext(ctx context.Context) (taskdisposition.OperatorDispositionSubject, error) {
	pin, err := td.store.PinRootContext(ctx)
	if err != nil {
		return taskdisposition.OperatorDispositionSubject{}, err
	}
	return td.operatorDispositionSubjectWithPinContext(ctx, pin)
}

func (td *TaskDir) operatorDispositionSubjectWithPinContext(ctx context.Context, pin RootPin) (taskdisposition.OperatorDispositionSubject, error) {
	var subject taskdisposition.OperatorDispositionSubject
	var err error
	if _, _, _, _, err = td.loadAndValidatePreparedSetContext(ctx); err != nil {
		return subject, err
	}
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil {
		return subject, err
	}
	evidence, err := lifetimeread.LoadEvidence(ctx, td)
	if err != nil {
		return subject, err
	}
	return disposition.Subject(rootbinding.Coordinates(pin), receipt, evidence, ctx.Err)
}

func (td *TaskDir) requireOperatorDispositionEligibleContext(ctx context.Context, subject taskdisposition.OperatorDispositionSubject, queue taskdisposition.OperatorDispositionQueue, native settlementnative.OperatorDispositionNative, inspection *taskfacts.TaskInspection, reading ControlReading) error {
	if inspection.HasPublication() {
		return fmt.Errorf("%w: real publication evidence must be collected", task.ErrTerminalTask)
	}
	evidence, err := lifetimeread.LoadEvidence(ctx, td)
	if err != nil {
		return err
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil {
		return err
	}
	if closure.Closed() {
		// A closure arriving after preparation disqualifies confirmation.
		// A successful confirmation proves its subject after the native checks.
		if reading == ProveControlReads {
			if err = td.store.acknowledgeDirectory(filepath.Join(td.Dir, lifetimepath.Directory)); err != nil {
				return err
			}
		}
		return fmt.Errorf("%w: canonical lifetime closure already exists", task.ErrTerminalTask)
	}
	return td.requireOperatorDispositionNativeContext(ctx, subject, queue, native)
}

func (td *TaskDir) requireOperatorDispositionNativeContext(ctx context.Context, subject taskdisposition.OperatorDispositionSubject, queue taskdisposition.OperatorDispositionQueue, native settlementnative.OperatorDispositionNative) error {
	if native == nil {
		return task.ErrInvalidPermit
	}
	if err := disposition.Queue(subject, queue); err != nil {
		return err
	}
	evidence, err := lifetimeread.LoadEvidence(ctx, td)
	if err != nil {
		return err
	}
	return settlementnative.Require(ctx, evidence, native)
}

func (td *TaskDir) commitOperatorDispositionContext(ctx context.Context, candidate *taskdisposition.OperatorDispositionRecord) (*taskdisposition.OperatorDispositionRecord, error) {
	readSame := func() (bool, error) {
		old, err := td.ReadOperatorDispositionContext(ctx)
		return err == nil && *old == *candidate, err
	}
	writeErr := td.recordSameContext(ctx, operatorDispositionName, candidate, readSame)
	for attempt := 0; ; attempt++ {
		winner, readErr := td.ReadOperatorDispositionContext(ctx)
		if readErr == nil {
			if *winner != *candidate {
				// A conflicting winner is reported only once proven durable.
				if ackErr := td.acknowledgeRecord(operatorDispositionName); ackErr != nil {
					return nil, errors.Join(writeErr, ackErr)
				}
				return winner, prooferr.Classify(task.ErrInvariantFault, writeErr)
			}
			if errors.Is(writeErr, prooferr.ErrUncertainDurability) {
				// The matching winner's publication proof failed; a retry
				// repeats it before anything is confirmed.
				return nil, writeErr
			}
			return winner, writeErr
		}
		if !task.RecordAbsent(readErr) || attempt != 0 || ctx.Err() != nil {
			return nil, errors.Join(writeErr, readErr)
		}
		// Only this authoritative absence permits replay of the SAME candidate.
		writeErr = errors.Join(writeErr, td.recordSameContext(ctx, operatorDispositionName, candidate, readSame))
	}
}

func (td *TaskDir) confirmOperatorDispositionWithExclusionContext(ctx context.Context, queue taskdisposition.OperatorDispositionQueue, challenge string, native settlementnative.OperatorDispositionNative) (*taskdisposition.OperatorDispositionRecord, error) {
	existing, err := td.ReadOperatorDispositionContext(ctx)
	if err == nil {
		return td.confirmExistingDisposition(existing, challenge)
	}
	if !task.RecordAbsent(err) {
		return nil, err
	}
	subject, err := td.operatorDispositionSubjectContext(ctx)
	if err != nil {
		return nil, err
	}
	actual, err := taskdisposition.OperatorDispositionChallenge(subject)
	if err != nil {
		return nil, err
	}
	if actual != challenge {
		if err = td.proveDispositionSubject(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: settlement challenge is stale; prepare and review the exact task again", taskfault.ErrIdentityMismatch)
	}
	inspection, err := td.InspectPublicationContext(ctx)
	if err != nil {
		return nil, err
	}
	if err = td.requireOperatorDispositionEligibleContext(ctx, subject, queue, native, inspection, ProveControlReads); err != nil {
		return nil, err
	}
	// The existing exclusions already retain maintenance SH. Use the same
	// support validation as the normal opener without reacquiring its lock.
	if err = td.store.probeFilesystemSupport(ctx); err != nil {
		return nil, err
	}
	after, err := td.operatorDispositionSubjectContext(ctx)
	if err != nil {
		return nil, err
	}
	if err = td.proveDispositionSubject(); err != nil {
		return nil, err
	}
	if after != subject {
		return nil, fmt.Errorf("%w: settlement subject changed before commit", taskfault.ErrIdentityMismatch)
	}
	candidate := &taskdisposition.OperatorDispositionRecord{SchemaVersion: task.SchemaVersion, Subject: subject, Challenge: challenge, ConfirmedAt: persisttime.Timestamp()}
	return td.commitOperatorDispositionContext(ctx, candidate)
}

func (td *TaskDir) confirmExistingDisposition(existing *taskdisposition.OperatorDispositionRecord, challenge string) (*taskdisposition.OperatorDispositionRecord, error) {
	// A retry after a failed publication can observe a winner that is
	// visible but not yet durable. Repeat its barrier, and that of the
	// lifetime records it names, before confirming. The record's own
	// barrier covers the receipt in the task directory.
	if err := td.store.acknowledgeDirectory(filepath.Join(td.Dir, lifetimepath.Directory)); err != nil {
		return nil, err
	}
	if err := td.acknowledgeRecord(operatorDispositionName); err != nil {
		return nil, err
	}
	if existing.Challenge != challenge {
		return nil, fmt.Errorf("%w: another operator disposition already won", task.ErrInvariantFault)
	}
	return existing, nil
}

// A confirmation compares the lifetime facts and the task's receipt. Both
// directories must be proven before committing or rejecting that subject.
func (td *TaskDir) proveDispositionSubject() error {
	if err := td.store.acknowledgeDirectory(filepath.Join(td.Dir, lifetimepath.Directory)); err != nil {
		return err
	}
	return td.store.acknowledgeDirectory(td.Dir)
}
