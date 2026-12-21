package taskdir

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submission"
)

// PrepareSubmission reserves and immediately publishes the submission. It is
// the eager composition kept for fixtures that seed a submitted task; a
// supervisor submission reserves instead and publishes only at add.
func (td *TaskDir) PrepareSubmission(supervisor supervisorref.SupervisorRef) (_ *SubmissionPermit, resultErr error) {
	return td.PrepareSubmissionContext(context.Background(), supervisor)
}

// PrepareSubmissionContext is PrepareSubmission within the caller's context.
func (td *TaskDir) PrepareSubmissionContext(ctx context.Context, supervisor supervisorref.SupervisorRef) (*SubmissionPermit, error) {
	reservation, err := td.ReserveSubmissionContext(ctx, supervisor)
	if err != nil {
		return nil, err
	}
	if err = td.publishSubmissionContext(ctx, reservation.data); err != nil {
		return nil, errors.Join(err, reservation.Release())
	}
	return newSubmissionPermit(td.TaskID, reservation.lease, reservation.record), nil
}

// ReserveSubmissionContext takes submission ownership and freezes the exact
// submit.json candidate without publishing it. The marker is evidence that
// an add may have started, so it is published only by
// SubmissionReservation.PublishAndConsumeContext immediately before the add;
// a failure before then leaves the task free to submit again.
func (td *TaskDir) ReserveSubmissionContext(ctx context.Context, supervisor supervisorref.SupervisorRef) (_ *SubmissionReservation, resultErr error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	if err := td.store.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return nil, err
	}
	if err := td.admissionLock.LockEXNonblockingContext(ctx); err != nil {
		return nil, errors.Join(err, td.store.maintLock.Unlock())
	}
	success := false
	defer func() {
		if !success {
			resultErr = errors.Join(resultErr, td.admissionLock.Unlock(), td.store.maintLock.Unlock())
		}
	}()
	req, meta, specHash, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return nil, td.store.visibleRecordRefusal(td.Dir, err)
	}
	if !submission.MatchesSupervisor(supervisor, meta) {
		return nil, td.store.visibleRecordRefusal(td.Dir, taskfault.ErrIdentityMismatch)
	}
	exists, err := td.store.exists(filepath.Join(td.Dir, "submit.json"))
	if err != nil {
		return nil, err
	}
	if exists {
		// The refusal stands on a submission a crash could still remove
		// until its directory barrier is repeated.
		if err = td.acknowledgeRecord("submit.json"); err != nil {
			return nil, err
		}
		return nil, task.ErrAlreadySubmitted
	}
	if err = td.requireTaskLaunchPermissionContext(ctx); err != nil {
		return nil, err
	}
	if err = td.validateExecutionDirectories(ctx, req); err != nil {
		return nil, err
	}
	rec, err := submission.Candidate(td.store.RootID, td.TaskID, specHash, metaHash, supervisor, persisttime.Timestamp())
	if err != nil {
		return nil, err
	}
	data, err := recordcodec.MarshalControl(rec)
	if err != nil {
		return nil, err
	}
	lease := newAdmissionLease(td.admissionLock, td.store.maintLock)
	td.mu.Lock()
	td.admissionLease = lease
	td.mu.Unlock()
	success = true
	return newSubmissionReservation(td, lease, rec, data), nil
}

// publishSubmissionContext creates submit.json once from frozen bytes; the
// create includes its directory barrier. The caller's reservation already
// holds maintenance SH, so publication acquires no lock of its own.
func (td *TaskDir) publishSubmissionContext(ctx context.Context, data []byte) error {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	_, cleanupErr, commitErr := td.store.stageReaderOwnedContext(ctx, td.Dir, "submit.json", bytes.NewReader(data), td.store.faultInjector)
	return errors.Join(commitErr, cleanupErr)
}

// SubmissionReservation holds submission ownership and the frozen submit.json
// candidate of one task. It publishes nothing until the add is about to start:
// PublishAndConsumeContext is the only way to use it, so the marker can never
// be skipped, and a reservation released before then leaves no record.
// Copies share one private state, so they cannot duplicate authority.
type SubmissionReservation struct {
	td     *TaskDir
	record tasksubmit.SubmitRecord
	data   []byte
	state  *permitState
	lease  *AdmissionLease
}

func newSubmissionReservation(td *TaskDir, lease *AdmissionLease, record tasksubmit.SubmitRecord, data []byte) *SubmissionReservation {
	state := &permitState{taskID: td.TaskID}
	lease.state.permit = state
	return &SubmissionReservation{td: td, record: record, data: data, state: state, lease: lease}
}

// TaskID names the reserved task.
func (r *SubmissionReservation) TaskID() string {
	if r == nil || r.state == nil {
		return ""
	}
	return r.state.taskID
}

// Record returns a copy of the frozen candidate while the reservation holds.
func (r *SubmissionReservation) Record() (*tasksubmit.SubmitRecord, error) {
	if r == nil || r.lease == nil || r.state == nil {
		return nil, task.ErrInvalidPermit
	}
	r.lease.state.mu.Lock()
	defer r.lease.state.mu.Unlock()
	if r.lease.state.released || r.lease.state.permit != r.state {
		return nil, task.ErrInvalidPermit
	}
	record := r.record
	return &record, nil
}

// PublishAndConsumeContext uses the reservation once, immediately before the
// add starts: it rechecks launch permission and creates submit.json from the
// frozen candidate, including its directory barrier. Any error means the add
// must not start; a marker linked before a failed barrier stays as evidence
// and is never removed. Publication holds the reservation state, so Release
// cannot interleave with it; it acquires no lock, publishing under the
// maintenance SH the reservation already holds.
func (r *SubmissionReservation) PublishAndConsumeContext(ctx context.Context) error {
	if r == nil || r.td == nil || r.lease == nil || r.state == nil {
		return task.ErrInvalidPermit
	}
	r.lease.state.mu.Lock()
	defer r.lease.state.mu.Unlock()
	err := r.publishLocked(ctx)
	r.state.failed = r.state.failed || err != nil
	return err
}

// publishLocked is called with the reservation state locked.
func (r *SubmissionReservation) publishLocked(ctx context.Context) error {
	if r.lease.state.released || r.lease.state.permit != r.state {
		return task.ErrInvalidPermit
	}
	if r.state.consumed {
		return task.ErrPermitAlreadyUsed
	}
	if err := r.td.requireTaskLaunchPermissionContext(ctx); err != nil {
		return err
	}
	r.state.consumed = true
	return r.td.publishSubmissionContext(ctx, r.data)
}

// PublicationFailed reports whether a use of the reservation returned an
// error: the submission then failed at the reservation, before any add.
func (r *SubmissionReservation) PublicationFailed() bool {
	if r == nil || r.lease == nil || r.state == nil {
		return false
	}
	r.lease.state.mu.Lock()
	defer r.lease.state.mu.Unlock()
	return r.state.failed
}

// IsConsumed reports whether publication was attempted.
func (r *SubmissionReservation) IsConsumed() bool {
	if r == nil || r.lease == nil {
		return false
	}
	return isConsumed(r.state, r.lease.state)
}

// Release ends submission ownership. Releasing an unused reservation leaves
// no submission record.
func (r *SubmissionReservation) Release() error {
	if r == nil {
		return nil
	}
	return r.lease.Release()
}

func (td *TaskDir) ReadSubmission() (*tasksubmit.SubmitRecord, error) {
	_, meta, spec, hash, err := td.loadAndValidatePreparedSet()
	if err != nil {
		return nil, err
	}
	var r tasksubmit.SubmitRecord
	if err = td.store.readRecord(filepath.Join(td.Dir, "submit.json"), &r); err != nil {
		return nil, err
	}
	if err = submission.Validate(&r, td.store.RootID, td.TaskID, spec, hash, meta); err != nil {
		return nil, err
	}
	return &r, nil
}
