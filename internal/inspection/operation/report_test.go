package operation

import (
	"errors"
	"maps"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// completedReportFixture leaves a started, received, completed and observed
// operation on disk with no open handle.
func completedReportFixture(t *testing.T) (store *taskdir.Store, taskID, dir string) {
	t.Helper()
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.RecordReceipt(42))
	opfixture.Must(t, op.Complete(contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0)))
	opfixture.Must(t, op.RecordWorkerSuccess(42))
	opfixture.Must(t, op.Close())
	return store, request.TaskID, filepath.Join(store.Root, "inspections", request.TaskID)
}

// A report handle checks the same records as an acting handle and issues no
// durability barrier, so a failing barrier cannot fail it.
func TestOperationReportHandleReadsWithoutProof(t *testing.T) {
	store, taskID, dir := completedReportFixture(t)
	barriers, err := journaltest.WithBarriers(t, store, dir, func() error {
		report, loadErr := LoadOperationReportContext(t.Context(), store, taskID)
		if loadErr != nil {
			return loadErr
		}
		receipt, receiptErr := report.ReceiptContext(t.Context())
		if receiptErr == nil && (receipt.NumericTaskID == nil || *receipt.NumericTaskID != 42) {
			t.Errorf("report receipt = %+v, want target 42", receipt)
		}
		result, succeeded, resultErr := report.ReadWorkerResultContext(t.Context())
		if resultErr == nil && (!succeeded || result == nil || result.Reason != contract.ResultEligible) {
			t.Errorf("report worker result = %+v succeeded=%t, want the eligible success", result, succeeded)
		}
		_, _, completedErr := report.ReadCompletedContext(t.Context())
		return errors.Join(receiptErr, resultErr, completedErr, report.Close())
	})
	if err != nil || barriers.Count(dir) != 0 {
		t.Fatalf("report reads = %v with %d journal barriers, want none", err, barriers.Count(dir))
	}
}

// The acting handle proves what it read before returning it: a failed barrier
// is uncertain durability and no receipt is returned.
func TestOperationActingHandleProvesItsReads(t *testing.T) {
	store, taskID, dir := completedReportFixture(t)
	acting, err := LoadOperationContext(t.Context(), store, taskID)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, acting.Close()) })
	var receipt contract.ReceiptRecord
	read := func() (readErr error) {
		receipt, readErr = acting.ReceiptContext(t.Context())
		return readErr
	}
	barriers, err := journaltest.WithBarriers(t, store, dir, read)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || barriers.Count(dir) != 1 || receipt.NumericTaskID != nil {
		t.Fatalf("acting receipt over a failed proof = %+v, %v with %d barriers; want uncertain durability from the one proof and no receipt", receipt, err, barriers.Count(dir))
	}
	barriers, err = journaltest.WithBarriers(t, store, "", read)
	if err != nil || barriers.Count(dir) != 1 || receipt.NumericTaskID == nil {
		t.Fatalf("acting receipt retry = %+v, %v with %d barriers; want the receipt behind one proof", receipt, err, barriers.Count(dir))
	}
}

// Nothing a report handle read was proven, so its record writers refuse.
func TestOperationReportHandleRefusesRecordWriters(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, op.Close())
	report, err := LoadOperationReportContext(t.Context(), store, request.TaskID)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, report.Close()) })
	writers := map[string]func() error{
		"start claim": func() error {
			_, claimErr := report.ClaimStart(time.Unix(101, 0))
			return claimErr
		},
		"submission claim": func() error {
			_, claimErr := report.ClaimSubmission(time.Unix(101, 0))
			return claimErr
		},
		"receipt":     func() error { return report.RecordReceipt(42) },
		"completion":  func() error { return report.Complete(contract.ResultUnavailable, nil, time.Unix(102, 0)) },
		"worker exit": func() error { return report.RecordWorkerExitContext(t.Context(), 42, false) },
		"stop claim": func() error {
			_, _, claimErr := report.ClaimStop(report.Deadline())
			return claimErr
		},
		"stop reply":       func() error { return report.RecordStopReplyContext(t.Context(), 42, "kill", true) },
		"stop observation": func() error { return report.RecordStopObservationContext(t.Context(), 42) },
		"lifetime termination": func() error {
			_, recordErr := report.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationBudget)
			return recordErr
		},
	}
	before := journaltest.Snapshot(t, store.Root)
	for name, write := range writers {
		if writeErr := write(); !errors.Is(writeErr, ErrReportHandle) {
			t.Errorf("%s through a report handle = %v, want ErrReportHandle", name, writeErr)
		}
	}
	if after := journaltest.Snapshot(t, store.Root); !maps.Equal(before, after) {
		t.Error("a refused writer changed the journal")
	}
}
