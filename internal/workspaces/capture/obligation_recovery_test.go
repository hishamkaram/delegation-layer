package capture

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func TestWorkspaceReleaseRecoversObligationAfterReservationCrash(t *testing.T) {
	for _, discard := range []bool{false, true} {
		t.Run(map[bool]string{false: "retain-on-capture-failure", true: "discard-authorized"}[discard], func(t *testing.T) {
			fixture := recoveryfixture.NewRecoveryFixture(t)
			action := releasecontract.ReleaseAction{
				SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID,
				ID: strings.Repeat("e", 32), Discard: discard, BudgetNanos: int64(37 * time.Second),
			}
			subject, err := fixture.Resource.RecordReleaseAction(t.Context(), action)
			if err != nil {
				t.Fatal(err)
			}
			reservation, err := fixture.Resource.Reserve(t.Context(), subject)
			if err != nil {
				t.Fatal(err)
			}
			fixture.Restart(t)
			recoveryfixture.RecoveryUseOwner(t, fixture)
			handled, err := restoreWorkspaceCaptureObligation(t.Context(), fixture.Store, fixture.Resource, reservation, wssubmission.OperationOptions{})
			if err != nil || handled {
				t.Fatalf("release obligation recovery handled=%v error=%v", handled, err)
			}
			obligation, err := fixture.Resource.CaptureObligation(t.Context(), reservation.Sequence)
			if err != nil || obligation.Subject != subject || obligation.Predecessor != nil || obligation.BudgetNanos != action.BudgetNanos {
				t.Fatalf("recovered release obligation = %+v, error = %v", obligation, err)
			}
			if err = fixture.Resource.ReleaseCaptureAuthorized(t.Context(), obligation); err != nil {
				t.Fatalf("recovered release lost original authorization: %v", err)
			}
		})
	}
}
