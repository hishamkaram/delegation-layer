package inspectionqueue

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/queuefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// A submission whose receipt published but whose staged file was not
// removed stands as a matched queue row: admission does not fail it, and the
// stage cleanup fault reaches the diagnostic reporter instead of being lost.
func TestMatchedSubmissionReportsItsReceiptStageCleanupFault(t *testing.T) {
	f := queuefixture.NewSubmission(t)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()
	queuefixture.RequireReady(t, f.Store, f.Supervisor, ctx)

	fault := &queuefixture.ReceiptCleanupFault{}
	f.Store.SetFaultInjector(fault)
	t.Cleanup(func() { f.Store.SetFaultInjector(nil) })
	var reported []error
	report := func(err error) { reported = append(reported, err) }
	_, err := SubmitOnce(ctx, f.Operation, f.Supervisor, f.Runner, f.Store.Root, report)
	f.Store.SetFaultInjector(nil)
	if !fault.Failed {
		t.Fatal("receipt stage cleanup was never reached")
	}
	if err != nil {
		t.Fatalf("matched submission with a published receipt = %v; want success", err)
	}
	if len(reported) != 1 || !errors.Is(reported[0], task.ErrStageCleanup) {
		t.Fatalf("reported stage cleanup faults = %v; want one ErrStageCleanup", reported)
	}
	receipt, err := f.Operation.ReceiptContext(ctx)
	if err != nil || receipt.NumericTaskID == nil || *receipt.NumericTaskID != 9 {
		t.Fatalf("receipt = %+v, %v; want the matched queue row 9", receipt, err)
	}
}
