package inspectionlifetime

import (
	"errors"
	"testing"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

func TestTimelyCompletedInspectionEvidenceRequiresTermination(t *testing.T) {
	_, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, true)
	ready, err := TimelyCompletion(t.Context(), operation)
	if ready || err != nil {
		t.Fatalf("completion without lifetime termination entered observation grace: ready=%t err=%v", ready, err)
	}
}

func TestTimelyCompletedInspectionEvidenceRejectsBudgetTermination(t *testing.T) {
	_, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, true)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationBudget)
	ready, err := TimelyCompletion(t.Context(), operation)
	if ready || !errors.Is(err, inspectioncontract.ErrAdmissionExpired) {
		t.Fatalf("budget termination entered completion observation grace: ready=%t err=%v", ready, err)
	}
}
