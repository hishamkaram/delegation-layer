package inspectionlifetime

import (
	"testing"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
)

func TestValidateLegacyEndedInspectionLifetimeAcceptsHistoricalSuccess(t *testing.T) {
	_, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, true)
	if err := operation.RecordWorkerSuccessContext(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}

	if err := ValidateInspectionLifetime(t.Context(), operation, operation.Request().TaskID, job); err != nil {
		t.Fatalf("historical ended inspection was rejected during migration: %v", err)
	}
}
