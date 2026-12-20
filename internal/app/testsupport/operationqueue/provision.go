package operationqueue

import (
	"testing"
	"time"

	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

// ClosedProvision gives the natively provisioned resource the
// closed provision helper that retained-checkout reuse requires, so a later
// dispatch can attach to it without scheduling a helper.
func ClosedProvision(t *testing.T, fixture Fixture, resource *workspaceresource.Resource) {
	t.Helper()
	store, request := fixture.Lineage.Store, resource.Request()
	operationID, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	digest := taskdigest.ComputeSHA256([]byte("provision " + operationID))
	helper := workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: operationID, WorkspaceID: request.WorkspaceID,
		Kind: workspace.OperationProvision, Subject: usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: request.TaskID, SHA256: request.RequestSHA256},
		Deadline: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano), WorkerExecutable: "/fixture/delegate-run", WorkerSHA256: digest,
		Supervisor: supervisorfixturegeneration.ContinuationSupervisorRef(store.Root, digest, "unix:/fixture/pueue.sock"),
	}
	operation, err := workspaceoperation.OpenOperation(t.Context(), store, helper)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}()
	if err = resource.RecordOperation(t.Context(), helper); err != nil {
		t.Fatal(err)
	}
	operationlife.SeedRealOperationClosure(t, store, operation, workspaceclosure.OperationClosed)
}
