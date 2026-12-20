package taskdir

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submission"
)

func (td *TaskDir) ReadSupervisorReceipt() (*supervisorreceipt.SupervisorReceipt, error) {
	submit, err := td.ReadSubmission()
	if err != nil {
		return nil, err
	}
	var r supervisorreceipt.SupervisorReceipt
	if err = td.store.readRecord(filepath.Join(td.Dir, "supervisor.ref.json"), &r); err != nil {
		return nil, &controlfact.ControlFactError{ResourceKind: "task", ResourceID: td.TaskID, FactKind: "evidence_record", Name: "supervisor.ref.json", ReasonCode: "supervisor_receipt_unavailable", NextAction: "inspect_task", Cause: err}
	}
	if err = submission.MatchReceipt(&r, submit); err != nil {
		return nil, recordfault.Content(err)
	}
	return &r, nil
}

// ReadDurableSupervisorReceipt is ReadSupervisorReceipt for a caller that
// treats the task as admitted on it: a runner start, a dispatch result or a
// staged recovery. The receipt and its submission share the task directory,
// so one barrier after the reads proves both. Status keeps
// ReadSupervisorReceipt.
func (td *TaskDir) ReadDurableSupervisorReceipt() (*supervisorreceipt.SupervisorReceipt, error) {
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil {
		return nil, td.store.visibleRecordRefusal(td.Dir, err)
	}
	if err = td.acknowledgeRecord("supervisor.ref.json"); err != nil {
		return nil, err
	}
	return receipt, nil
}

// matchSubmittedReceipt checks a candidate receipt against the submission it
// read. The candidate's own validity is input-only; a mismatch is a verdict on
// the submission, released only once that submission is proven.
func (td *TaskDir) matchSubmittedReceipt(r *supervisorreceipt.SupervisorReceipt, submit *tasksubmit.SubmitRecord) error {
	if err := supervisorreceipt.ValidateSupervisorReceipt(r); err != nil {
		return err
	}
	if err := submission.MatchReceipt(r, submit); err != nil {
		if ackErr := td.acknowledgeRecord("submit.json"); ackErr != nil {
			return ackErr
		}
		return err
	}
	return nil
}

func (td *TaskDir) RecordSupervisorReceipt(r supervisorreceipt.SupervisorReceipt) (resultErr error) {
	if err := td.store.maintLock.LockSHNonblocking(); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.store.maintLock.Unlock()) }()
	submit, err := td.ReadSubmission()
	if err != nil {
		return td.store.visibleRecordRefusal(td.Dir, err)
	}
	if err = td.matchSubmittedReceipt(&r, submit); err != nil {
		return err
	}
	return td.recordSame("supervisor.ref.json", r, func() (bool, error) {
		old, e := td.ReadSupervisorReceipt()
		return e == nil && submission.SameReceipt(old, &r), e
	})
}

// RecordSupervisorReceiptContext records the receipt of a fresh submission.
// Its caller published and proved submit.json earlier in the same chain
// (SubmissionReservation.PublishAndConsumeContext), so it adds no barrier.
func (td *TaskDir) RecordSupervisorReceiptContext(ctx context.Context, r supervisorreceipt.SupervisorReceipt) error {
	return td.recordSupervisorReceiptContext(ctx, r, false)
}

// RecordRecoveredSupervisorReceiptContext records a receipt on a submission
// an earlier process published, as a staged recovery does. That submission
// is proven before the receipt follows from it.
func (td *TaskDir) RecordRecoveredSupervisorReceiptContext(ctx context.Context, r supervisorreceipt.SupervisorReceipt) error {
	return td.recordSupervisorReceiptContext(ctx, r, true)
}

func (td *TaskDir) recordSupervisorReceiptContext(ctx context.Context, r supervisorreceipt.SupervisorReceipt, proveSubmission bool) (resultErr error) {
	if ctx == nil {
		return context.Canceled
	}
	if err := td.store.maintLock.LockSH(ctx); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.store.maintLock.Unlock()) }()
	submit, err := td.ReadSubmission()
	if err != nil {
		return td.store.visibleRecordRefusal(td.Dir, err)
	}
	if proveSubmission {
		if err = td.acknowledgeRecord("submit.json"); err != nil {
			return err
		}
	}
	if err = td.matchSubmittedReceipt(&r, submit); err != nil {
		return err
	}
	return td.recordSameContext(ctx, "supervisor.ref.json", r, func() (bool, error) {
		old, e := td.ReadSupervisorReceipt()
		return e == nil && submission.SameReceipt(old, &r), e
	})
}
