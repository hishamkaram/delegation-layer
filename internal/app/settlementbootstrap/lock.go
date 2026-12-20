package settlementbootstrap

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func With(ctx context.Context, store *taskdir.Store, action func(context.Context) error) error {
	entered := false
	err := pueue.WithExistingBootstrapLockContext(ctx, store.Root, func(locked context.Context) error { entered = true; return action(locked) })
	if !entered && task.RecordAbsent(err) {
		return &controlfact.ControlFactError{ResourceKind: "root", ResourceID: store.RootID, FactKind: "evidence_record", Name: ".supervisor/bootstrap.lock", ReasonCode: "supervisor_not_initialized", NextAction: "inspect_supervisor", Cause: err}
	}
	return err
}
