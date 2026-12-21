package dispatchfailure_test

import (
	"errors"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"

	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
)

// The host owns wire decoding; the application owns the public recovery action
// for the decoded canonical causes and reason.
func TestHistoricalPreparationRefusalPublicGuidance(t *testing.T) {
	for _, independent := range []error{nil, errors.New("opaque host cleanup fault")} {
		cause := &recoveryfault.PrivateRecoveryError{
			ReasonCode: "historical_target_not_ready",
			Err:        errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, infraprotocol.ErrOwnerRequest, independent),
		}
		public := dispatchfailure.Classify(cause, "not_created")
		if public.Code != "supervisor_upgrade_required" || public.ReasonCode != "historical_target_not_ready" || public.NextAction != "stop_and_report" || public.RecoveryCommand != "" {
			t.Fatalf("historical refusal invited a migration loop: %+v", public)
		}
	}
}
