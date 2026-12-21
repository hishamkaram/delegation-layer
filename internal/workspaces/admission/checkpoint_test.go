package admission_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	wsadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	wscheckpoint "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func TestCheckpointRecoveryRetainsPartialResource(t *testing.T) {
	fixture := checkpointtest.NewReserved(t)
	store := fixture.Recovery.Store
	unlocks := wsadmission.HoldContendedUse(t, store, fixture.Recovery.Resource.Request().WorkspaceID)
	var retained *wsadmission.AdmissionCleanupError
	var partial *taskdir.LifetimeOwnerCleanupError
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if partial != nil {
			if releaseErr := partial.Lease().Release(); releaseErr != nil {
				t.Error(releaseErr)
				return
			}
		}
		if retained != nil {
			if closeErr := retained.Admission().Close(); closeErr != nil {
				t.Error(closeErr)
				return
			}
		}
	})
	_, err := wscheckpoint.ObserveCheckpoint(t.Context(), store, wssubmission.OperationOptions{}, fixture.Operation.Request().OperationID)
	hasPartial := errors.As(err, &partial)
	if !hasPartial || !errors.As(err, &retained) || unlocks() != 1 || wspending.PendingError(err) {
		t.Fatalf("checkpoint lost resource/root ownership: %v (unlocks %d)", err, unlocks())
	}
}
