package inspectionreplay

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/prooffixture"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestIncompleteMarkerlessReplayKeepsAnUnprovenAbsenceUncertain(t *testing.T) {
	t.Run("markerless replay", func(t *testing.T) {
		store, operation, _ := prooffixture.Incomplete(t)
		saved := operation.Request().Binding
		saved.DefinitionRevision = providercontract.RuntimeInspectionRevision
		saved.CapabilitySHA256 = ""
		current := saved
		current.CapabilitySHA256 = taskdigest.ComputeSHA256([]byte("refreshed capability"))
		clear := prooffixture.FailProofs(t, store, 0)
		allowed, err := allowIncompleteMarkerlessRuntimeReplay(t.Context(), operation, saved, current)
		prooffixture.RequireUncertainOnly(t, err)
		if allowed {
			t.Fatalf("markerless replay over an unproven absence = %t, %v; want uncertain durability", allowed, err)
		}
		clear()
		if allowed, err := allowIncompleteMarkerlessRuntimeReplay(t.Context(), operation, saved, current); !allowed || err != nil {
			t.Fatalf("markerless replay retry = %t, %v; want the proven incomplete journal allowed", allowed, err)
		}
	})
}

// A managed worker changed under a completed inspection is replayed only on
// its eligible completion. When that completion's proof fails, the replay
// returns the uncertainty a retry resolves instead of declaring the journal
// corrupt.
func TestManagedInspectionReplayKeepsAnUnprovenCompletionUncertain(t *testing.T) {
	store, operation, _ := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(t, inspectioncontract.ResultEligible, true, false, taskmeta.RunnerOwnershipManaged)
	binding := operation.Request().Binding
	allow := prooffixture.ProofsOf(t, store, func() error {
		authorized, err := operation.ManagedWorkerUpgradeAuthorizedContext(t.Context())
		if authorized {
			return errors.New("fixture already authorizes the managed upgrade")
		}
		return err
	})
	clear := prooffixture.FailProofs(t, store, allow)
	prooffixture.RequireUncertainOnly(t, validateManagedInspectionReplay(t.Context(), operation, binding))
	clear()
	if err := validateManagedInspectionReplay(t.Context(), operation, binding); err != nil {
		t.Fatalf("managed replay retry = %v; want the proven eligible completion accepted", err)
	}
}
