package testsupport

import (
	"testing"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func NewPlaced(t *testing.T, store *taskdir.Store, id, config, cause string) (*taskdir.TaskDir, *lifetimerecord.LifetimeRegistrationRecord) {
	t.Helper()
	td := placedTask(t, store, id, config)
	registration := RecordLifetime(t, td, NewPlacement(t), cause)
	BindView(t, registration)
	return td, registration
}

func placedTask(t *testing.T, store *taskdir.Store, id, config string) *taskdir.TaskDir {
	t.Helper()
	td, _ := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, store, id, false, nil, config)
	t.Cleanup(func() {
		if err := td.Close(); err != nil {
			t.Error(err)
		}
	})
	return td
}
