package resource

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

func NewFinalizeFixture(t *testing.T) (*taskdir.Store, *workspaceresource.Resource) {
	t.Helper()
	store, resource, _, _ := NewResourceForFinalizeTests(t)
	return store, resource
}

func NewResourceForFinalizeTests(t *testing.T) (*taskdir.Store, *workspaceresource.Resource, string, string) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "workspace-finalize-state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeErr := store.Close()
		if closeErr != nil {
			t.Error(closeErr)
		}
	})
	workspaceID, taskID := strings.Repeat("d", 32), strings.Repeat("e", 32)
	request := registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, WorkspaceID: workspaceID, TaskID: taskID,
		RequestSHA256: taskdigest.ComputeSHA256([]byte("finalize request")), SourceCwd: filepath.Join(t.TempDir(), "source"),
		Container: filepath.Join(t.TempDir(), "container"), BudgetNanos: int64(time.Minute),
	}
	resource, err := workspaceresource.EstablishResource(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeErr := resource.Close()
		if closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store, resource, workspaceID, taskID
}
