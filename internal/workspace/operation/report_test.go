package operation

import (
	"errors"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

func TestOperationReportHandleRefusesWritesAndBorrowedClose(t *testing.T) {
	operation := newOperationValidationFixture(t, contract.OperationVerify)
	view := operation.Reporting()
	if _, err := view.SubmissionPermit(t.Context()); !errors.Is(err, wrecord.ErrReportHandle) {
		t.Fatalf("submission permit through a report view = %v, want ErrReportHandle", err)
	}
	if created, err := view.Claim(t.Context(), "submission.json"); !errors.Is(err, wrecord.ErrReportHandle) || created {
		t.Fatalf("claim through a report view = %t, %v; want ErrReportHandle", created, err)
	}
	if err := view.RecordReceipt(t.Context(), 7); !errors.Is(err, wrecord.ErrReportHandle) {
		t.Fatalf("receipt through a report view = %v, want ErrReportHandle", err)
	}
	if err := view.Close(); !errors.Is(err, wrecord.ErrReportHandle) {
		t.Fatalf("Close of a borrowed view = %v, want ErrReportHandle", err)
	}
	if _, err := operation.Receipt(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("origin after the refused view calls = %v; want a live journal with no receipt", err)
	}
}

var operationReportMethods = []string{
	"CheckLaunchPermission", "CheckpointCandidate", "CheckpointReceipt", "CheckpointRemovalAttempts",
	"CheckpointRemovalReceipt", "Close", "Deadline", "Digest", "Receipt", "Reporting", "Request", "Result",
	"SubmissionClaimed", "TryAcquireLifetimeOwner",
}

// Every record writer of an operation refuses through a report view. The
// lifetime methods it inherits are refused by their own owner.
func TestEveryOperationWriterRefusesThroughAReportHandle(t *testing.T) {
	operation := newOperationValidationFixture(t, contract.OperationVerify)
	journaltest.RequireEveryWriterRefuses(t, operation.Reporting(), operation.control, operationReportMethods, reflect.TypeFor[*taskdir.ControlLifetime]())
}
