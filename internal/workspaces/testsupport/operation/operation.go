package operation

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	guardianfixture "github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

func NewOperation(t *testing.T) (*taskdir.Store, *workspaceoperation.Operation) {
	t.Helper()
	return NewOperationDeadline(t, time.Now().Add(time.Hour))
}

func NewOperationDeadline(t *testing.T, deadline time.Time) (*taskdir.Store, *workspaceoperation.Operation) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	digest := taskdigest.ComputeSHA256([]byte("workspace-operation"))
	request := workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID,
		WorkspaceID: strings.Repeat("b", 32), OperationID: guardianfixture.TaskID,
		Kind: workspace.OperationCapture, Subject: usecontract.Subject{Kind: usecontract.SubjectTask, ID: strings.Repeat("c", 32), SHA256: digest},
		Deadline: deadline.UTC().Format(time.RFC3339Nano), WorkerExecutable: "/fixture/delegate-run", ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
		Supervisor: supervisorfixturegeneration.ContinuationSupervisorRef(store.Root, digest, "unix:/fixture/pueue.sock"),
	}
	operation, err := workspaceoperation.OpenOperation(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := operation.Close(); err != nil {
			t.Error(err)
		}
	})
	return store, operation
}
