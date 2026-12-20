package journalfixture

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

// Open shares real store setup with both public and private journal tests.
func Open[R io.Closer](t *testing.T, establish func(context.Context, *taskdir.Store, registrationcontract.ResourceRequest) (R, error)) (*taskdir.Store, R, registrationcontract.ResourceRequest) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	request := registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, WorkspaceID: journaltest.ID('a'), TaskID: journaltest.ID('b'),
		RequestSHA256: journaltest.SHA('c'), SourceCwd: filepath.Join(t.TempDir(), "source"), Container: filepath.Join(t.TempDir(), "container"), BudgetNanos: int64(time.Minute),
	}
	resource, err := establish(t.Context(), store, request)
	if err != nil {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store, resource, request
}

func Close(t *testing.T, resource io.Closer) {
	t.Helper()
	if closeErr := resource.Close(); closeErr != nil {
		t.Error(closeErr)
	}
}
