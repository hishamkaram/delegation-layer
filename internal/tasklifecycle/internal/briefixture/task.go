package briefixture

import (
	"testing"

	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func New(t *testing.T) (*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	store, td, req := testsupport.NewAppTestTask(t, false)
	t.Cleanup(func() { testsupport.CloseAppTestTask(t, store, td) })
	return store, td, req
}
