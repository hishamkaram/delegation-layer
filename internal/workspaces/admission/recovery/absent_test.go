package recovery_test

import (
	"testing"

	workspacerecovery "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/recovery"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/inspectionhold"
)

func TestWorkspaceAbsentInspectionDoesNotRequireRecoveryPort(t *testing.T) {
	fixture, reservation := inspectionhold.Reserve(t)
	if err := workspacerecovery.ReconcileUnlaunchedAdmission(t.Context(), fixture.Store, fixture.Resource, reservation, nil); err != nil {
		t.Fatal(err)
	}
	closed, err := fixture.Resource.ReservationClosed(t.Context(), reservation.Sequence)
	if err != nil || closed.Disposition != "aborted-not-launched" {
		t.Fatalf("absent inspection changed admission abort semantics: %+v, %v", closed, err)
	}
}
