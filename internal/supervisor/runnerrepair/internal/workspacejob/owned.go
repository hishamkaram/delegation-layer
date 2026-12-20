package workspacejob

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

// Owned preserves a helper's immutable recorded runner. This queue
// transition cannot replace or relabel it as a provider inspection.
func Owned(ctx context.Context, store *taskdir.Store, supervisor *pueue.Client, job queuestatus.Job, id string) (owned bool, resultErr error) {
	operation, err := workspaceoperation.LoadOperation(ctx, store, id)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	request := operation.Request()
	identity := queueprotocol.InspectionIdentity{RootID: store.RootID, TaskID: id, QueueGroup: "default"}
	// Runner repair completes on this answer, so a recorded predecessor is proven.
	matches, err := scanread.Prove.MigrationMatches(store.Root, supervisor.Binding(), request.Supervisor)
	if err != nil {
		return true, err
	}
	if !matches || job.Label == nil || *job.Label != identity.Label() || job.Group != identity.Group() {
		return true, taskfault.ErrIdentityMismatch
	}
	return true, nil
}
