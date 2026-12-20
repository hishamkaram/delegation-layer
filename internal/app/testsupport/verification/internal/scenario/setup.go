package scenario

import (
	"strings"
	"testing"
	"time"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	checkoutfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/mapping"
)

type OpenStore func(string) (*taskdir.Store, error)

func New(t *testing.T, open OpenStore, arguments []string) (*taskdir.Store, *workspaceoperation.Operation, string) {
	t.Helper()
	resource, workdir := checkoutfixture.New(t)
	store, err := open(resource.StateRoot())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	digest := taskdigest.ComputeSHA256([]byte("environment verification"))
	request := workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, WorkspaceID: resource.Request().WorkspaceID,
		OperationID: strings.Repeat("c", 32), Kind: workspace.OperationVerify,
		Subject:  usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: strings.Repeat("e", 32), SHA256: digest},
		Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano), WorkerExecutable: "/fixture/delegate-run", WorkerSHA256: digest,
		Supervisor: admissioncleanupfixture.ContinuationSupervisorRef(store.Root, digest, "unix:/fixture/pueue.sock"),
		Arguments:  arguments,
	}
	operation, err := workspaceoperation.OpenOperation(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store, operation, workdir
}
