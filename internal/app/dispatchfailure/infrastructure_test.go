package dispatchfailure

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func TestInfrastructureIncompatibleCannotEnterMigrationLoop(t *testing.T) {
	for _, cause := range []error{
		infraprotocol.ErrOwnerIncompatible,
		errors.Join(infraprotocol.ErrOwnerIncompatible, queueprotocol.ErrPrivateSupervisorMigrationRequired),
		errors.Join(infraprotocol.ErrOwnerIncompatible, pueue.ErrPrivateSupervisorMigrationBusy),
	} {
		for _, record := range []string{"not_created", "created"} {
			failure := Classify(cause, record)
			if failure.Code != "supervisor_owner_incompatible" || failure.NextAction != "stop_and_report" || failure.RecoveryCommand != "" {
				t.Fatalf("incompatible owner entered migration/status loop: %+v", failure)
			}
			if failureview.Message(failure.Code) == "" {
				t.Fatal("incompatible owner has no public guidance")
			}
		}
	}
}
