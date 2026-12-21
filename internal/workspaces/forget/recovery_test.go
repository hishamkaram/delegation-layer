package forget

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func TestWorkspaceForgetFirstHelperCannotRenewIntentDeadline(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	intent, err := EnsureForgetIntent(t.Context(), fixture.Store, fixture.Resource, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	subject, err := wsbinding.ForgetSubject(intent)
	if err != nil {
		t.Fatal(err)
	}
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, strings.Repeat("b", 32), workspace.OperationForget, subject)
	request.Deadline = intent.Deadline
	if _, err = fixture.Resource.AssociateOperation(t.Context(), wsbinding.ForgetPurpose(intent), request); err != nil {
		t.Fatal(err)
	}
	if err = wsbinding.ValidateActionRequest(t.Context(), fixture.Resource, request); err != nil {
		t.Fatal(err)
	}
	request.Deadline = time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
	if err = wsbinding.ValidateActionRequest(t.Context(), fixture.Resource, request); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("first helper renewed the immutable forget deadline: %v", err)
	}
}

func TestWorkspaceForgetObserverRecoversFirstHelperWithoutDeadlineRenewal(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	intent := forgetcontract.ForgetIntent{
		SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID,
		OperationID: strings.Repeat("a", 32), BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano),
	}
	if err := fixture.Resource.RecordForgetIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	subject, err := wsbinding.ForgetSubject(intent)
	if err != nil {
		t.Fatal(err)
	}
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, strings.Repeat("b", 32), workspace.OperationForget, subject)
	request.Deadline = intent.Deadline
	operation, err := workspaceoperation.OpenOperation(t.Context(), fixture.Store, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if _, err = fixture.Resource.AssociateOperation(t.Context(), wsbinding.ForgetPurpose(intent), request); err != nil {
		t.Fatal(err)
	}
	operationID, handled, recoverErr := ReconcileForgetOperation(t.Context(), fixture.Store, fixture.Resource, wssubmission.OperationOptions{}, false, 0)
	if !handled || operationID != request.OperationID || !errors.Is(recoverErr, workspace.ErrPending) {
		t.Fatalf("first-helper recovery failed: id=%s handled=%v error=%v", operationID, handled, recoverErr)
	}
	fence, err := operation.ReadLifetimeUnlaunchedContext(t.Context())
	if err != nil || fence.Deadline != intent.Deadline {
		t.Fatalf("observer renewed or launched expired first attempt: fence=%+v error=%v", fence, err)
	}
	ids, err := fixture.Resource.OperationIDs(t.Context())
	if err != nil || len(ids) != 1 || ids[0] != request.OperationID {
		t.Fatalf("observer authorized a different attempt: operations=%v error=%v", ids, err)
	}
}
