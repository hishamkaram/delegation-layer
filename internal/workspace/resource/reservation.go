package resource

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	usepolicy "github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/reservation"
)

// Reservation returns the latest active reservation. A closed latest
// reservation means the resource is currently unused, not that an older
// reservation should be revived.
func (r *Resource) Reservation(ctx context.Context) (usecontract.Reservation, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (usecontract.Reservation, error) {
		var reservation usecontract.Reservation
		sequence, present, active, err := latestReservationHead(tx)
		if err != nil {
			return reservation, err
		}
		if !present {
			return reservation, os.ErrNotExist
		}
		if !active {
			return reservation, tx.Refuse(errors.Join(task.ErrEvidenceFault, os.ErrNotExist))
		}
		reservation, err = readReservationTx(tx, r.request.WorkspaceID, sequence)
		if err != nil {
			return reservation, wrecord.Require(tx, err)
		}
		closed, closeErr := readReservationClosedTx(tx, r.request.WorkspaceID, sequence)
		if task.RecordAbsent(closeErr) {
			return reservation, nil
		}
		if closeErr != nil {
			return reservation, closeErr
		}
		if err = usepolicy.MatchClosure(closed, reservation); err != nil {
			return reservation, tx.Refuse(err)
		}
		reservation = usecontract.Reservation{}
		return reservation, os.ErrNotExist
	})
}

// ReservationClosed reads one exact closure record. It never infers closure
// from a missing active reservation or from a native process observation.
func (r *Resource) ReservationClosed(ctx context.Context, sequence uint64) (usecontract.ReservationClosed, error) {
	if sequence == 0 {
		return usecontract.ReservationClosed{}, taskfault.ErrIdentityMismatch
	}
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (usecontract.ReservationClosed, error) {
		return readReservationClosedTx(tx, r.request.WorkspaceID, sequence)
	})
}

// Reserve serializes every managed user irrespective of provider/session.
// The transaction ends before any external admission or command starts.
func (r *Resource) Reserve(ctx context.Context, subject usecontract.Subject) (usecontract.Reservation, error) {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return usecontract.Reservation{}, err
	}
	if err := usecontract.ValidateSubject(subject); err != nil {
		return usecontract.Reservation{}, err
	}
	return wrecord.LockedValue(ctx, r.control, func(tx *taskdir.ControlTransaction) (usecontract.Reservation, error) {
		var reservation usecontract.Reservation
		err := r.reserveTx(ctx, tx, subject, &reservation)
		return reservation, err
	})
}

func (r *Resource) reserveTx(ctx context.Context, tx *taskdir.ControlTransaction, subject usecontract.Subject, result *usecontract.Reservation) error {
	if err := r.requireReservable(tx); err != nil {
		return err
	}
	sequence, present, active, err := latestReservationHead(tx)
	if err != nil {
		return err
	}
	if !present {
		*result = usecontract.Reservation{SchemaVersion: task.SchemaVersion, WorkspaceID: r.request.WorkspaceID, Sequence: 1, Subject: subject}
		return putReservationTx(tx, *result)
	}
	if !active {
		return tx.Refuse(errors.Join(task.ErrEvidenceFault, os.ErrNotExist))
	}
	return r.reserveAfterHead(tx, sequence, subject, result)
}

func (r *Resource) requireReservable(tx *taskdir.ControlTransaction) error {
	_, present, err := readOptionalReleaseTx(tx, r.request.WorkspaceID)
	if err != nil {
		return err
	}
	if !present {
		return nil
	}
	return tx.Refuse(contract.ErrReleased)
}

func (r *Resource) reserveAfterHead(tx *taskdir.ControlTransaction, sequence uint64, subject usecontract.Subject, result *usecontract.Reservation) error {
	if subject.Kind == usecontract.SubjectAdmission {
		if err := requireOpenAdmissionSubject(tx, r.request.WorkspaceID, sequence, subject); err != nil {
			return err
		}
	}
	current, err := readReservationTx(tx, r.request.WorkspaceID, sequence)
	if err != nil {
		return wrecord.Require(tx, err)
	}
	closed, closeErr := readReservationClosedTx(tx, r.request.WorkspaceID, sequence)
	var closure *usecontract.ReservationClosed
	if !task.RecordAbsent(closeErr) {
		if closeErr != nil {
			return closeErr
		}
		closure = &closed
	}
	next, create, err := usepolicy.Next(current, closure, subject)
	if err != nil {
		return tx.Refuse(err)
	}
	*result = next
	if !create {
		return nil
	}
	return putReservationTx(tx, next)
}

func requireOpenAdmissionSubject(tx *taskdir.ControlTransaction, workspaceID string, latest uint64, subject usecontract.Subject) error {
	for sequence := uint64(1); sequence <= latest; sequence++ {
		reservation, err := readReservationTx(tx, workspaceID, sequence)
		if err != nil {
			return wrecord.Require(tx, err)
		}
		if reservation.Subject != subject {
			continue
		}
		if closed, closeErr := readReservationClosedTx(tx, workspaceID, sequence); closeErr == nil {
			if closed.Disposition != usepolicy.Aborted {
				return tx.Refuse(task.ErrRequestConflict)
			}
			continue
		} else if !task.RecordAbsent(closeErr) {
			return closeErr
		}
		return nil
	}
	return nil
}

// CloseReservation accepts only the coordinator's already-proven disposition.
// This storage method never decides whether a native lifetime is safe.
func (r *Resource) CloseReservation(ctx context.Context, reservation usecontract.Reservation, disposition, captureID string) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := usepolicy.Validate(reservation, r.request.WorkspaceID, reservation.Sequence); err != nil {
		return err
	}
	closed := usecontract.ReservationClosed{
		SchemaVersion: task.SchemaVersion,
		WorkspaceID:   reservation.WorkspaceID,
		Sequence:      reservation.Sequence,
		Disposition:   disposition,
		CaptureID:     captureID,
	}
	if err := usepolicy.ValidateClosure(closed, r.request.WorkspaceID); err != nil {
		return err
	}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		current, err := readReservationTx(tx, r.request.WorkspaceID, reservation.Sequence)
		if err != nil {
			return err
		}
		if current != reservation {
			return tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		if _, err = tx.Put(usepolicy.ClosureName(reservation.Sequence), closed); err != nil {
			return err
		}
		return tx.Verify(usepolicy.ClosureName(reservation.Sequence), closed)
	})
}

func readReservationTx(tx *taskdir.ControlTransaction, workspaceID string, sequence uint64) (usecontract.Reservation, error) {
	if sequence == 0 {
		return usecontract.Reservation{}, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	var reservation usecontract.Reservation
	if err := tx.Read(usepolicy.Name(sequence), &reservation); err != nil {
		return usecontract.Reservation{}, wrecord.ClassifyRead(err)
	}
	if !usepolicy.Matches(reservation, workspaceID, sequence) {
		return usecontract.Reservation{}, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
	}
	if err := usecontract.ValidateSubject(reservation.Subject); err != nil {
		return usecontract.Reservation{}, wrecord.Refuse(tx, err)
	}
	if err := tx.Verify(usepolicy.Name(sequence), reservation); err != nil {
		return usecontract.Reservation{}, err
	}
	return reservation, nil
}

func readReservationClosedTx(tx *taskdir.ControlTransaction, workspaceID string, sequence uint64) (usecontract.ReservationClosed, error) {
	if sequence == 0 {
		return usecontract.ReservationClosed{}, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	var closed usecontract.ReservationClosed
	if err := tx.Read(usepolicy.ClosureName(sequence), &closed); err != nil {
		return usecontract.ReservationClosed{}, wrecord.ClassifyRead(err)
	}
	if err := usepolicy.ValidateClosure(closed, workspaceID); err != nil {
		return usecontract.ReservationClosed{}, wrecord.Refuse(tx, err)
	}
	if closed.Sequence != sequence {
		return usecontract.ReservationClosed{}, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
	}
	if err := tx.Verify(usepolicy.ClosureName(sequence), closed); err != nil {
		return usecontract.ReservationClosed{}, err
	}
	return closed, nil
}

func putReservationTx(tx *taskdir.ControlTransaction, reservation usecontract.Reservation) error {
	if reservation.Sequence == 0 {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	if err := usecontract.ValidateSubject(reservation.Subject); err != nil {
		return err
	}
	if _, err := tx.Put(usepolicy.Name(reservation.Sequence), reservation); err != nil {
		return err
	}
	return tx.Verify(usepolicy.Name(reservation.Sequence), reservation)
}

func latestReservationHead(tx *taskdir.ControlTransaction) (uint64, bool, bool, error) {
	names, err := tx.RecordNames()
	if err != nil {
		return 0, false, false, err
	}
	seq, present, active, err := usepolicy.Head(names)
	if err != nil {
		return 0, false, false, tx.Refuse(err)
	}
	return seq, present, active, nil
}

// ReservationAt reads one exact reservation, whether open or closed. It lets a
// task projection select its own use instead of the resource's latest use.
func (r *Resource) ReservationAt(ctx context.Context, sequence uint64) (usecontract.Reservation, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (usecontract.Reservation, error) {
		return readReservationTx(tx, r.request.WorkspaceID, sequence)
	})
}

// AdmissionAborted prevents a dead admission owner from creating a task on a
// later replay. The coordinator holds AcquireUseOwner while proving not-launched.
func (r *Resource) RecordAdmissionAborted(ctx context.Context, reservation usecontract.Reservation) error {
	return r.CloseReservation(ctx, reservation, usepolicy.Aborted, "")
}

// LatestReservation returns the latest durable usage identity even after its
// separate closure record exists. No mutable last-use pointer is introduced.
func (r *Resource) LatestReservation(ctx context.Context) (usecontract.Reservation, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (usecontract.Reservation, error) {
		var reservation usecontract.Reservation
		sequence, present, _, err := latestReservationHead(tx)
		if err != nil {
			return reservation, err
		}
		if !present {
			return reservation, os.ErrNotExist
		}
		reservation, err = readReservationTx(tx, r.request.WorkspaceID, sequence)
		return reservation, err
	})
}
