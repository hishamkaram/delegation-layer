package taskdir

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// TaskLaunchRefusedContext is the canonical ordinary-task refusal reader.
// Terminal publication and permanent stops remain their own authorities;
// this reader never creates a replacement outcome, deadline, or native fact.
func (td *TaskDir) TaskLaunchRefusedContext(ctx context.Context) (bool, error) {
	_, digest, err := td.permanentLaunchRefusalContext(ctx)
	return digest != "" && err == nil, err
}

// Outcome wins first; otherwise ReadStopRecords supplies requests in stable ID
// order. Hash the canonical validated record, never a new composite proof.
// The refusing record is acknowledged before it grants terminal authority: a
// publication that failed after its link leaves it visible but not durable.
func (td *TaskDir) permanentLaunchRefusalContext(ctx context.Context) (string, string, error) {
	name, digest, err := td.readLaunchRefusalContext(ctx, proveUnlaunched)
	if err != nil || digest == "" {
		return name, digest, err
	}
	if err = td.acknowledgeRecord(name); err != nil {
		return "", "", err
	}
	return name, digest, nil
}

func (td *TaskDir) findPermanentLaunchRefusalContext(ctx context.Context) (string, string, error) {
	return td.readLaunchRefusalContext(ctx, observeUnlaunched)
}

func (td *TaskDir) unlaunchedPreparation(ctx context.Context, reading unlaunchedReading) (*taskmeta.MetaRecord, string, string, error) {
	_, meta, spec, hash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil && reading != observeUnlaunched {
		err = td.store.visibleRecordRefusal(td.Dir, err)
	}
	return meta, spec, hash, err
}

func (td *TaskDir) readLaunchRefusalContext(ctx context.Context, reading unlaunchedReading) (string, string, error) {
	if err := persisttime.Err(ctx); err != nil {
		return "", "", err
	}
	meta, specHash, metaHash, err := td.unlaunchedPreparation(ctx, reading)
	if err != nil {
		return "", "", err
	}
	outcome, err := td.readWinnerRecordContext(ctx, meta, specHash, metaHash)
	if contextErr := ctx.Err(); contextErr != nil {
		return "", "", contextErr
	}
	if err == nil {
		data, marshalErr := recordcodec.MarshalControl(outcome)
		if marshalErr != nil {
			return "", "", marshalErr
		}
		return "outcome.json", taskdigest.ComputeSHA256(data), nil
	}
	if !errors.Is(err, errNoOutcome) {
		if reading != observeUnlaunched {
			err = td.store.visibleRecordRefusal(td.Dir, err)
		}
		return "", "", err
	}
	records, err := td.ReadStopRecords()
	if err = errors.Join(err, ctx.Err()); err != nil {
		if reading != observeUnlaunched {
			err = td.stopReadRefusal(err)
		}
		return "", "", err
	}
	for _, record := range records {
		if record.Request != nil && stoprecord.PermanentLaunchRefusalCause(record.Request.Cause) {
			data, marshalErr := recordcodec.MarshalControl(record.Request)
			if marshalErr != nil {
				return "", "", marshalErr
			}
			return filepath.Join("stop", record.Request.RequestID+stopinventory.RequestSuffix), taskdigest.ComputeSHA256(data), nil
		}
	}
	return "", "", nil
}

// RequireTaskLaunchPermissionContext applies the current canonical ordinary
// launch refusal, rather than interpreting historical submission receipts.
// Callers retain their actual admission lease across this check and mutation.
func (td *TaskDir) RequireTaskLaunchPermissionContext(ctx context.Context) error {
	if td == nil {
		return task.ErrInvalidPermit
	}
	return td.requireTaskLaunchPermissionContext(ctx)
}

func (td *TaskDir) requireTaskLaunchPermissionContext(ctx context.Context) error {
	if err := td.store.requireNamespaceUnrefusedContext(ctx, td.TaskID); err != nil {
		return err
	}
	if err := td.store.proveTaskNotRetiredContext(ctx, td.TaskID); err != nil {
		return err
	}
	refused, err := td.TaskLaunchRefusedContext(ctx)
	if err != nil {
		return err
	}
	if refused {
		return task.ErrTerminalTask
	}
	return nil
}

// ProveUserStopRequestedContext is the lifetime owner's user-stop view. The
// owner terminates the provider on a request, so a request it finds is proven
// durable first: a crash must not remove the cause of a termination already
// carried out. No request costs no barrier. Automatic abandonment remains a
// separate permanent refusal cause.
func (td *TaskDir) ProveUserStopRequestedContext(ctx context.Context) (bool, error) {
	requested, err := td.UserStopRequestedContext(ctx)
	if err != nil {
		return false, td.stopReadRefusal(err)
	}
	if !requested {
		return false, nil
	}
	if err = td.store.acknowledgeDirectory(filepath.Join(td.Dir, stopDirectory)); err != nil {
		return false, err
	}
	return true, nil
}

// UserStopRequestedContext reports a visible user stop for an observer, such
// as a continuation offer. It includes observed stops: an acknowledgement
// never revokes the original cancellation or authorizes a later provider
// launch.
func (td *TaskDir) UserStopRequestedContext(ctx context.Context) (bool, error) {
	if err := persisttime.Err(ctx); err != nil {
		return false, err
	}
	records, err := td.ReadStopRecords()
	if err = errors.Join(err, ctx.Err()); err != nil {
		return false, err
	}
	for _, record := range records {
		if record.Request != nil && record.Request.Cause == "user" {
			return true, nil
		}
	}
	return false, nil
}

// ProveUnlaunchedTaskContext elects the existing lifetime owner before taking
// the run lock. A busy owner is not proof. Durable refusal fences later owners.
func (td *TaskDir) ProveUnlaunchedTaskContext(ctx context.Context) (proven bool, resultErr error) {
	proven, _, resultErr = td.ProveUnlaunchedTaskReferenceContext(ctx)
	return proven, resultErr
}

// ProveUnlaunchedTaskReferenceContext returns the validated permanent refusal's
// canonical digest under the same lifetime/run ownership as the existing proof.
// Unlike fencing, this also accepts submitted tasks and never writes a refusal.
func (td *TaskDir) ProveUnlaunchedTaskReferenceContext(ctx context.Context) (proven bool, referenceSHA256 string, resultErr error) {
	return td.unlaunchedTaskReferenceContext(ctx, proveUnlaunched)
}

// ReadUnlaunchedTaskReferenceContext applies the same refusal and absence proof
// using only existing owner/run locks. A missing or busy lifetime-owner lock is
// unproven; it creates no lock, directory, refusal or lifetime evidence. Explicit
// task settlement retains ProveUnlaunchedTaskReferenceContext's creating path.
// It reports current state, so it issues no barrier for the refusal it reads.
func (td *TaskDir) ReadUnlaunchedTaskReferenceContext(ctx context.Context) (proven bool, referenceSHA256 string, resultErr error) {
	return td.unlaunchedTaskReferenceContext(ctx, observeUnlaunched)
}

// unlaunchedReading says what a caller does with a permanent refusal it finds.
type unlaunchedReading int

const (
	// observeUnlaunched reports the refusal: no lock is created, no barrier
	// is issued and nothing is written.
	observeUnlaunched unlaunchedReading = iota
	// proveUnlaunched acts on the refusal, so the record is proven durable.
	proveUnlaunched
	// fenceUnlaunched also records the automatic abandonment when no
	// refusal exists and the task was never submitted.
	fenceUnlaunched
)

func (td *TaskDir) unlaunchedTaskReferenceContext(ctx context.Context, reading unlaunchedReading) (proven bool, referenceSHA256 string, resultErr error) {
	createOwner := reading != observeUnlaunched
	defer func() {
		if resultErr != nil {
			proven, referenceSHA256 = false, ""
		}
	}()
	if td == nil {
		return false, "", task.ErrInvalidPermit
	}
	owner, err := td.tryAcquireLifetimeOwner(ctx, createOwner)
	if owner != nil {
		defer func() { resultErr = owner.ReleaseWithError(resultErr) }()
	}
	if !lifetimeOwnerCleanupFault(err) && (lockcontention.Only(err) || (!createOwner && dirscan.Absent(err))) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	return td.withUnlaunchedTaskRunLockContext(ctx, reading)
}

// ProveUnlaunchedTaskOwnedContext requires the caller's lifetime-owner lease.
// It shares the conditional fence's run critical section and evidence checks.
func (td *TaskDir) ProveUnlaunchedTaskOwnedContext(ctx context.Context) (proven bool, resultErr error) {
	proven, _, resultErr = td.withUnlaunchedTaskRunLockContext(ctx, proveUnlaunched)
	return proven, resultErr
}

// The caller holds lifetime ownership; fencing additionally holds admission.
// Both paths use this run critical section without reacquiring the run lock.
func (td *TaskDir) withUnlaunchedTaskRunLockContext(ctx context.Context, reading unlaunchedReading) (proven bool, referenceSHA256 string, resultErr error) {
	fence := reading == fenceUnlaunched
	if err := persisttime.Err(ctx); err != nil {
		return false, "", err
	}
	if err := td.runLock.LockEXNonblockingContext(ctx); lockcontention.Only(err) {
		return false, "", nil
	} else if err != nil {
		return false, "", err
	}
	defer func() { resultErr = errors.Join(resultErr, td.runLock.Unlock()) }()
	if _, _, _, err := td.unlaunchedPreparation(ctx, reading); err != nil {
		return false, "", err
	}
	eligible, err := td.unlaunchedTaskEvidenceContext(ctx)
	if err != nil || !eligible {
		return false, "", err
	}
	if fence {
		// Inspect both primary paths: a receipt's validating reader depends
		// on submit.json and cannot establish an orphaned receipt's absence.
		unsubmitted, readErr := td.taskRecordsAbsentContext(ctx, "submit.json", "supervisor.ref.json")
		if readErr != nil || !unsubmitted {
			return false, "", readErr
		}
	}
	refusal := td.permanentLaunchRefusalContext
	if reading == observeUnlaunched {
		refusal = td.findPermanentLaunchRefusalContext
	}
	name, digest, err := refusal(ctx)
	if err != nil {
		return false, "", err
	}
	if name != "outcome.json" {
		unselected, readErr := td.taskRecordsAbsentContext(ctx, "result.txt", "publish.reject")
		if readErr != nil || !unselected {
			return false, "", readErr
		}
	}
	return td.provePermanentRefusalLockedContext(ctx, fence, digest)
}

func (td *TaskDir) taskRecordsAbsentContext(ctx context.Context, names ...string) (bool, error) {
	for _, name := range names {
		present, err := td.store.entryExists(filepath.Join(td.Dir, name))
		if err = errors.Join(err, ctx.Err()); err != nil || present {
			return false, err
		}
	}
	return true, nil
}

func (td *TaskDir) provePermanentRefusalLockedContext(ctx context.Context, fence bool, digest string) (bool, string, error) {
	var err error
	if digest == "" && fence {
		if err = td.recordAutomaticAbandonmentContext(ctx); err != nil {
			return false, "", err
		}
		_, digest, err = td.permanentLaunchRefusalContext(ctx)
	}
	if err != nil || digest == "" {
		return false, "", err
	}
	if err = ctx.Err(); err != nil {
		return false, "", err
	}
	return true, digest, nil
}

func (td *TaskDir) unlaunchedTaskEvidenceContext(ctx context.Context) (bool, error) {
	evidence, err := lifetimeread.LoadEvidence(ctx, td)
	if err != nil {
		return false, err
	}
	if !lifetimeread.Empty(evidence) {
		return false, nil
	}
	absent, err := td.taskRecordsAbsentContext(ctx, "provider.start", "provider.started.json", "provider.exit", "provider.ref.json")
	if err != nil || !absent {
		return false, err
	}
	return td.unlaunchedTaskRawEmptyContext(ctx)
}

// Empty pre-start capture files can remain after initialization fails. Any
// captured bytes or unreadable raw evidence make past execution uncertain.
func (td *TaskDir) unlaunchedTaskRawEmptyContext(ctx context.Context) (bool, error) {
	names, err := td.admittedRawNames()
	if err != nil {
		return false, err
	}
	for _, name := range names {
		_, readErr := td.store.readBytesContext(ctx, filepath.Join(td.Dir, "raw", name), 0)
		if prooferr.ContextInterruptionOnly(readErr) {
			return false, readErr
		}
		if readErr != nil && !task.RecordAbsent(readErr) {
			return false, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("pre-start raw evidence %s: %w", name, readErr))
		}
	}
	return true, nil
}
