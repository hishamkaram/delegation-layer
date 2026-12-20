package priorfixture

import (
	"path/filepath"
	"strings"
	"testing"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func New(t *testing.T, sealed bool, prior *taskspec.PriorSession) (*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, req := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("c", 32), sealed, prior)
	return store, td, req
}
