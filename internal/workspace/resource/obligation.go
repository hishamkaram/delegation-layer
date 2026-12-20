package resource

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	usepolicy "github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/reservation"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
)

func (r *Resource) RecordCaptureObligation(ctx context.Context, reservation usecontract.Reservation, subject usecontract.Subject) error {
	return r.RecordCaptureObligationWithBudget(ctx, reservation, subject, r.request.BudgetNanos)
}

func (r *Resource) RecordCaptureObligationWithBudget(ctx context.Context, reservation usecontract.Reservation, subject usecontract.Subject, budgetNanos int64) error {
	predecessor := subject
	return r.recordCaptureObligation(ctx, reservation, subject, &predecessor, budgetNanos)
}

func (r *Resource) recordCaptureObligation(ctx context.Context, reservation usecontract.Reservation, subject usecontract.Subject, predecessor *usecontract.Subject, budgetNanos int64) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := obligationrecord.ValidatePublication(reservation, r.request.WorkspaceID, subject, budgetNanos); err != nil {
		return err
	}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Verify(usepolicy.Name(reservation.Sequence), reservation); err != nil {
			return err
		}
		// Only a present, valid closure makes the reservation busy; a closure
		// that cannot be read is that read's own fault.
		if _, err := readReservationClosedTx(tx, r.request.WorkspaceID, reservation.Sequence); err == nil {
			return tx.Refuse(contract.ErrBusy)
		} else if !task.RecordAbsent(err) {
			return err
		}
		_, err := tx.Put(obligationrecord.Name(reservation.Sequence), usecontract.CaptureObligation{SchemaVersion: task.SchemaVersion, WorkspaceID: reservation.WorkspaceID, Sequence: reservation.Sequence, Subject: subject, Predecessor: predecessor, BudgetNanos: budgetNanos})
		return err
	})
}

func (r *Resource) CaptureObligation(ctx context.Context, sequence uint64) (usecontract.CaptureObligation, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (usecontract.CaptureObligation, error) {
		var record usecontract.CaptureObligation
		name := obligationrecord.Name(sequence)
		if err := tx.Read(name, &record); err != nil {
			return record, wrecord.ClassifyRead(err)
		}
		if err := obligationrecord.Validate(record, r.request.WorkspaceID, sequence); err != nil {
			return record, wrecord.Refuse(tx, err)
		}
		return record, tx.Verify(name, record)
	})
}
