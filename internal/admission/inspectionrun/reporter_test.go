package inspectionrun

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/stagecleanup"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Admission without a stage cleanup reporter is refused before any work, so
// a cleanup fault can never be dropped silently.
func TestInspectionAdmissionRequiresAStageCleanupReporter(t *testing.T) {
	f := queuefixture.NewSubmission(t)
	_, _, err := RunInspectionContext(t.Context(), f.Operation, f.Supervisor, f.Runner, f.Store.Root, nil)
	if !stagecleanup.MissingReporter(err) || !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("admission without a reporter = %v; want errNoStageCleanupReporter", err)
	}
	if _, receiptErr := f.Operation.ReceiptContext(t.Context()); !task.RecordAbsent(receiptErr) {
		t.Fatalf("refused admission committed a receipt: %v", receiptErr)
	}
}
