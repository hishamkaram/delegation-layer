package workspaceadmissionview_test

import (
	"errors"
	"strings"
	"testing"

	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func TestWorkspaceProvisionReuseRequiresOriginalHelperClosure(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: fixture.Resource.Request().TaskID, SHA256: fixture.Resource.Request().RequestSHA256}
	operation := recoveryfixture.OpenRecoveryOperation(t, fixture, strings.Repeat("a", 32), workspace.OperationProvision, subject)
	t.Cleanup(func() {
		if err := operation.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := workspaceadmission.RequireProvisionHelpersClosed(t.Context(), fixture.Store, fixture.Resource); !errors.Is(err, workspace.ErrPending) {
		t.Fatalf("reused checkout bypassed unfinished provision helper: %v", err)
	}
	operationlife.SeedRealOperationClosure(t, fixture.Store, operation, workspaceclosure.OperationClosed)
	if err := workspaceadmission.RequireProvisionHelpersClosed(t.Context(), fixture.Store, fixture.Resource); err != nil {
		t.Fatalf("closed provision helper prevented retained checkout reuse: %v", err)
	}
}
