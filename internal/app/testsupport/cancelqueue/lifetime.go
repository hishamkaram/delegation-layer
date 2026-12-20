package cancelqueue

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func WithLifetimeOwner(t *testing.T) (string, Fixture, string, *taskdir.TaskDir) {
	t.Helper()
	fixture := New(t)
	stateRoot := fixture.root
	taskID := fixture.CreateTask(t)

	ownerStore, err := taskdir.OpenStore(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	var ownerTask *taskdir.TaskDir
	var owner *taskdir.LifetimeOwnerLease
	t.Cleanup(fixture.track(t, func() error {
		if releaseErr := owner.Release(); releaseErr != nil {
			return releaseErr
		}
		if ownerTask != nil {
			if closeErr := ownerTask.Close(); closeErr != nil {
				return closeErr
			}
		}
		return ownerStore.Close()
	}))
	ownerTask, err = ownerStore.OpenTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	owner, err = ownerTask.AcquireLifetimeOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return stateRoot, fixture, taskID, ownerTask
}
