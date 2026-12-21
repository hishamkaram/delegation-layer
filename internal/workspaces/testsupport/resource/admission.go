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
	workspacecontainer "github.com/hishamkaram/delegation-layer/internal/workspace/resource/container"
)

func NewResource(t *testing.T) (*taskdir.Store, *workspaceresource.Resource) {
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
	return store, NewResourceInStore(t, store)
}

// NewResourceInStore borrows the caller-owned Store and owns only the Resource.
func NewResourceInStore(t *testing.T, store *taskdir.Store) *workspaceresource.Resource {
	t.Helper()
	resource, err := workspaceresource.EstablishResource(t.Context(), store, registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID,
		WorkspaceID: strings.Repeat("b", 32), TaskID: strings.Repeat("c", 32),
		RequestSHA256: taskdigest.ComputeSHA256([]byte("initial admission")),
		SourceCwd:     filepath.Join(filepath.Dir(store.Root), "source"),
		Container:     workspacecontainer.Path(store.Root, store.RootID), BudgetNanos: int64(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := resource.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return resource
}
