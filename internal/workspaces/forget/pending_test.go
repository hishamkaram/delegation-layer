package forget

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/ownerrelease"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func TestForgetIntentKeepsReleaseFaultInsteadOfBusy(t *testing.T) {
	fixture := ownerrelease.OwnerReleaseRecoveryFixture(t, operationtest.PersistUnfinishedVerification, operationtest.HelperID)
	if fixture == nil {
		return
	}
	fault := operationtest.InjectOwnerUnlockFault(t, fixture.Store, operationtest.HelperID)
	_, err := EnsureForgetIntent(t.Context(), fixture.Store, fixture.Resource, time.Minute)
	operationtest.RequirePendingJoinedFault(t, "forget inventory", err, fault)
	if errors.Is(err, workspace.ErrBusy) {
		t.Fatalf("release fault became contention: %v", err)
	}
	if _, err = fixture.Resource.ForgetIntent(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("faulted inventory published forget intent: %v", err)
	}
}

func TestForgetIntentControls(t *testing.T) {
	t.Run("pending only is busy", func(t *testing.T) {
		fixture, _ := operationtest.OpenUnfinishedHelper(t, workspace.OperationVerify)
		if _, err := EnsureForgetIntent(t.Context(), fixture.Store, fixture.Resource, time.Minute); !errors.Is(err, workspace.ErrBusy) || errors.Is(err, workspace.ErrPending) {
			t.Fatalf("pending inventory = %v, want bare busy", err)
		}
		if _, err := fixture.Resource.ForgetIntent(t.Context()); !task.RecordAbsent(err) {
			t.Fatalf("busy inventory published forget intent: %v", err)
		}
	})
	t.Run("closed helper without result", func(t *testing.T) {
		fixture := recoveryfixture.NewRecoveryFixture(t)
		operationtest.OpenWorkspaceHelper(t, fixture, operationtest.HelperID, workspace.OperationVerify, operationtest.VerificationSubject(operationtest.HelperID), time.Now().Add(-time.Second))
		intent, err := ForgetInventory(t.Context(), fixture.Store, fixture.Resource, time.Minute)
		if err != nil || len(intent.Artifacts) != 0 {
			t.Fatalf("fenced helper inventory = %+v, %v", intent, err)
		}
	})
}
