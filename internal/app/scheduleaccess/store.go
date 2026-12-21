package scheduleaccess

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/storeaccess"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Open refuses a replaced scheduler root without initializing it.
func Open(root, expectedRootID string, registry func() predicate.Registry, pin *taskdir.RootPin) (*taskdir.Store, error) {
	store, err := storeaccess.Open(context.Background(), root, registry, pin, false)
	if err != nil {
		return nil, err
	}
	if store.RootID != expectedRootID {
		return nil, prooferr.Classify(errors.Join(runfailure.ErrRootIdentity, taskfault.ErrIdentityMismatch), store.Close())
	}
	return store, nil
}
