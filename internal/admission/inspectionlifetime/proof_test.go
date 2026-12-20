package inspectionlifetime

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/prooffixture"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// The cleanup decisions, including the validation that gates queue-row
// removal for failed and succeeded jobs, that read an ended inspection's closure through an
// acting operation handle act only on proven closure: with the closure's
// proof failing, validation and recovery return uncertain durability instead
// of accepting the closure, and the proven retry accepts it.
func TestInspectionLifetimeDecisionsActOnlyOnAProvenClosure(t *testing.T) {
	store, operation := prooffixture.Completed(t)
	failed := queuestatus.Job{Succeeded: false}
	succeeded := queuestatus.Job{Succeeded: true}
	decisions := []struct {
		name string
		run  func() error
	}{
		{"failed-job validation", func() error {
			return ValidateInspectionLifetime(t.Context(), operation, operation.Request().IdentityID(), failed)
		}},
		{"succeeded-job validation", func() error {
			return ValidateInspectionLifetime(t.Context(), operation, operation.Request().IdentityID(), succeeded)
		}},
		{"recovery", func() error { return RecoverInspectionLifetime(t.Context(), operation) }},
	}
	for _, decision := range decisions {
		clear := prooffixture.FailProofs(t, store, 0)
		err := decision.run()
		clear()
		if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
			t.Fatalf("%s over an unproven closure = %v; want uncertain durability alone", decision.name, err)
		}
		if err = decision.run(); err != nil {
			t.Fatalf("%s over the proven closure = %v", decision.name, err)
		}
	}
}

func TestTimelyCompletedInspectionEvidenceRejectsMissingLifetimeRegistration(t *testing.T) {
	store, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, true)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	registrationPath := filepath.Join(store.Root, "inspections", operation.Request().TaskID, "lifetime-registration.json")
	if err := os.Remove(registrationPath); err != nil {
		t.Fatal(err)
	}

	ready, err := TimelyCompletion(t.Context(), operation)
	if ready {
		t.Fatal("missing lifetime registration was treated as pending")
	}
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing lifetime registration error = %v, want identity mismatch and os.ErrNotExist", err)
	}
}

// Lifetime validation that could not prove its evidence keeps the proof
// failure's own class: a caller must not read it as a migration that needs
// operator repair.
func TestInspectionLifetimeProofFailureIsNotMigrationRequired(t *testing.T) {
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(t, inspectioncontract.ResultEligible, true, false, taskmeta.RunnerOwnershipManaged)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	taskID := operation.Request().TaskID
	clear := prooffixture.FailProofs(t, store, 0)
	err := ValidateInspectionLifetime(t.Context(), operation, taskID, job)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("lifetime validation over a failed proof = %v; want uncertain durability without migration required", err)
	}
	// The operator is told the durability is unproven, not that the evidence
	// is invalid.
	if message := err.Error(); !strings.Contains(message, "lifetime evidence durability is unproven") || strings.Contains(message, "invalid") {
		t.Fatalf("lifetime validation over a failed proof reads %q; want unproven durability, not invalid evidence", message)
	}
	clear()
	if err = ValidateInspectionLifetime(t.Context(), operation, taskID, job); err != nil {
		t.Fatalf("lifetime validation retry = %v; want the proven lifetime accepted", err)
	}
}
