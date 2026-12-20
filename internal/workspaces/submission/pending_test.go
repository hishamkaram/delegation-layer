package submission

import (
	"errors"
	"testing"

	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/ownerrelease"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// loadOperation reopens a persisted operation; test cleanup closes it.
func loadOperation(t *testing.T, fixture *recoveryfixture.RecoveryFixture, operationID string) *workspaceoperation.Operation {
	t.Helper()
	operation, err := workspaceoperation.LoadOperation(t.Context(), fixture.Store, operationID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return operation
}

func TestSubmitOperationKeepsReleaseFaultBeforeSupervisor(t *testing.T) {
	fixture := ownerrelease.OwnerReleaseRecoveryFixture(t, operationtest.PersistUnfinishedVerification, operationtest.HelperID)
	if fixture == nil {
		return
	}
	operation := loadOperation(t, fixture, operationtest.HelperID)
	request := operation.Request()
	fault := operationtest.InjectOwnerUnlockFault(t, fixture.Store, operationtest.HelperID)
	err := SubmitOperation(t.Context(), fixture.Store, operation, OperationOptions{Runtime: operationtest.UnavailableRuntime{}})
	operationtest.RequirePendingJoinedFault(t, "submission", err, fault)
	if errors.Is(err, operationtest.ErrUnavailable) {
		t.Fatalf("submission opened the supervisor after a release fault: %v", err)
	}
	stored, err := workspaceoperation.LoadOperation(t.Context(), fixture.Store, operationtest.HelperID)
	if err != nil {
		t.Fatal(err)
	}
	if storedErr := stored.Close(); storedErr != nil || stored.Request().Deadline != request.Deadline || stored.Digest() != operation.Digest() {
		t.Fatalf("stored request changed: %+v, %v", stored.Request(), storedErr)
	}
}

func TestSubmitOperationControls(t *testing.T) {
	t.Run("pending only reaches the runtime", func(t *testing.T) {
		fixture, operation := operationtest.OpenUnfinishedHelper(t, workspace.OperationVerify)
		if err := SubmitOperation(t.Context(), fixture.Store, operation, OperationOptions{Runtime: operationtest.UnavailableRuntime{}}); !errors.Is(err, operationtest.ErrUnavailable) {
			t.Fatalf("pending submission = %v, want the canonical runtime path", err)
		}
	})
	t.Run("closed", func(t *testing.T) {
		fixture, operation := operationtest.OpenUnfinishedHelper(t, workspace.OperationVerify)
		operationlife.RunRealGuardianLifetime(t, fixture.Store, operation, func() {})
		if err := SubmitOperation(t.Context(), fixture.Store, operation, OperationOptions{Runtime: operationtest.UnavailableRuntime{}}); err != nil {
			t.Fatalf("closed submission = %v, want nil", err)
		}
	})
}
