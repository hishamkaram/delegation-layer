package operation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/nativefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/resultrecord"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func operationDir(store *taskdir.Store, op *Operation) string {
	return filepath.Join(store.Root, "inspections", op.request.IdentityID())
}

// A receipt whose content is invalid is an evidence fault only once proven.
func TestInvalidReceiptIsAnEvidenceFaultOnlyOnceProven(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	_, err := op.control.Put(recordname.Receipt, map[string]any{"schema_version": task.SchemaVersion, "request_sha256": op.Digest(), "numeric_task_id": -1})
	opfixture.Must(t, err)
	journaltest.RequireVerdictOnlyOnceProven(t, op.store, operationDir(op.store, op), 1, task.ErrEvidenceFault, func() error {
		_, receiptErr := op.ReceiptContext(t.Context())
		return receiptErr
	})
}

// A replayed request that no longer matches its saved record is an evidence
// fault only once the saved record is proven. Opening the journal directory
// issues the first proof; the second is the one the verdict owes.
func TestChangedRequestReplayIsAnEvidenceFaultOnlyOnceProven(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
	opfixture.Must(t, err)
	dir := operationDir(store, op)
	opfixture.Must(t, op.Close())
	changed := request
	changed.RequestedConfig.Model = "changed"
	journaltest.RequireVerdictOnlyOnceProven(t, store, dir, 2, task.ErrEvidenceFault, func() error {
		replayed, openErr := OpenOperation(store, changed, binding, time.Unix(200, 0).UTC())
		if openErr == nil {
			opfixture.Must(t, replayed.Close())
		}
		return openErr
	})
}

// A worker exit for another queue row than the saved receipt is an evidence
// fault only once the receipt is proven.
func TestWorkerExitForAnotherRowIsAnEvidenceFaultOnlyOnceProven(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.RecordReceipt(42))
	journaltest.RequireVerdictOnlyOnceProven(t, op.store, operationDir(op.store, op), 1, task.ErrEvidenceFault, func() error {
		return op.RecordWorkerExitContext(t.Context(), 43, false)
	})
}

// A saved stop request that no longer binds this operation is an evidence
// fault only once the request and receipt are proven.
func TestChangedStopRequestIsAnEvidenceFaultOnlyOnceProven(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	opfixture.Must(t, op.RecordReceipt(42))
	_, err := op.control.Put(recordname.StopRequest, contract.StopRequestRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: op.digest, NumericTaskID: 7, Supervisor: op.request.Binding.Supervisor, Deadline: op.request.Deadline})
	opfixture.Must(t, err)
	journaltest.RequireVerdictOnlyOnceProven(t, op.store, operationDir(op.store, op), 1, task.ErrEvidenceFault, func() error {
		return op.RecordStopObservationContext(t.Context(), 7)
	})
}

// A stop reply for another row than the saved stop request is an evidence
// fault only once the request is proven.
func TestStopReplyForAnotherRowIsAnEvidenceFaultOnlyOnceProven(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	opfixture.Must(t, op.RecordReceipt(42))
	_, err := op.control.Put(recordname.StopRequest, contract.StopRequestRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: op.digest, NumericTaskID: 42, Supervisor: op.request.Binding.Supervisor, Deadline: op.request.Deadline})
	opfixture.Must(t, err)
	journaltest.RequireVerdictOnlyOnceProven(t, op.store, operationDir(op.store, op), 1, task.ErrEvidenceFault, func() error {
		return op.RecordStopReplyContext(t.Context(), 43, "kill", true)
	})
}

// A refusal is never attached to an inspection whose result is already
// published; that conflict is decided only once the result is proven.
func TestRefusalAfterAPublishedResultIsAnEvidenceFaultOnlyOnceProven(t *testing.T) {
	op := continuationRefusalOperation(t, nil)
	result, err := resultrecord.New(contract.ResultUnavailable, nil, op.digest, op.factsLimit())
	opfixture.Must(t, err)
	_, err = op.control.Put(recordname.Result, result)
	opfixture.Must(t, err)
	refusal := contract.RefusalRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: op.Digest(), Reason: contract.RefusalPredecessorPruned, PredecessorTaskID: refusalPredecessorID}
	journaltest.RequireVerdictOnlyOnceProven(t, op.store, operationDir(op.store, op), 1, task.ErrEvidenceFault, func() error {
		return op.write(t.Context(), func(tx *taskdir.ControlTransaction) error {
			return putRefusalBeforeResult(tx, refusal)
		})
	})
}

// An unclassified record that sorts before every read record is reported as
// its operator fact only once the transaction's reads are proven. With that
// proof failing, preparation returns the failed proof alone; the proven retry
// reports the fact intact.
func TestUnclassifiedRecordSortingFirstIsReportedOnlyOnceProven(t *testing.T) {
	store, op, pin, queue := endedMaintenanceFixture(t)
	dir := operationDir(store, op)
	opfixture.Must(t, os.WriteFile(filepath.Join(dir, "0-unclassified.json"), []byte("{}"), 0o600))
	native := nativefixture.Observation{Boot: "inspection-boot"}
	fault := &journaltest.NthProof{Dir: dir, Fail: 1}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	_, _, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	store.SetFaultInjector(nil)
	var fact *controlfact.ControlFactError
	if fault.Seen() < 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.As(err, &fact) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("preparation over an unproven unclassified record = %v after %d proofs; want uncertain durability alone", err, fault.Seen())
	}
	_, _, err = op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	if !errors.As(err, &fact) || fact.ReasonCode != "unclassified_evidence_record" || fact.Name != "0-unclassified.json" || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("preparation over the proven unclassified record = %v; want the unclassified record fact", err)
	}
}
