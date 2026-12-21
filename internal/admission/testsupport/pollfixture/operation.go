package pollfixture

import (
	"os"
	"strings"
	"testing"
	"time"

	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Complete(t *testing.T, operation *inspectionop.Operation) {
	t.Helper()
	created, parseErr := time.Parse(time.RFC3339Nano, operation.Request().CreatedAt)
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	submission, claimErr := operation.ClaimSubmission(created.Add(time.Millisecond))
	if claimErr != nil {
		t.Fatal(claimErr)
	}
	if consumeErr := submission.ConsumeInspectionSubmission(); consumeErr != nil {
		t.Fatal(consumeErr)
	}
	if receiptErr := operation.RecordReceiptContext(t.Context(), 7); receiptErr != nil {
		t.Fatal(receiptErr)
	}
	start, startErr := operation.ClaimStart(created.Add(2 * time.Millisecond))
	if startErr != nil {
		t.Fatal(startErr)
	}
	if consumeErr := start.Consume(); consumeErr != nil {
		t.Fatal(consumeErr)
	}
	if completeErr := operation.Complete(inspectioncontract.ResultEligible, []byte(`{"eligible":true}`), created.Add(3*time.Millisecond)); completeErr != nil {
		t.Fatal(completeErr)
	}
}

func NewClient(t *testing.T, bound *pueue.Client, logPath string, observer func(queueprotocol.CommandEvent), extraEnvironment ...string) *pueue.Client {
	return admissionruntimefixture.NewObservedInspectionTestClient(t, bound, logPath, 10*time.Second, observer, extraEnvironment...)
}

func RequireCommandCount(t *testing.T, logPath string, want int) {
	t.Helper()
	invocations, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(invocations), "arg=status\n"); count != want {
		t.Fatalf("status command count=%d want=%d log=%s", count, want, invocations)
	}
}
